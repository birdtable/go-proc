//go:build unix

package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// cutShort is what the fake tool panics with where a test ends Move's caller.
type cutShort struct{}

// moving is a fake of one system's tool for a service of one file: system, and what the tool made of the
// file when it last read it. Its launchd runs the program of each plist it takes, as RunAtLoad has it,
// and prints which program that is; its systemd says whether the file changed since its last reload.
type moving struct {
	*system
	path    string              // the service's file
	read    string              // the file's text when the tool last read it
	started string              // the file's text by which the tool last started the program
	refuses string              // the tool loads no file with this text in it; empty for none
	silent  bool                // a bootstrap of a file that is not loaded exits 0
	other   bool                // the enable of another unit waits for a reload, as from systemd 255
	cut     int                 // the call before which the caller ends, counted from 1; 0 for none
	cutAt   string              // the verb before which the caller ends; empty for none
	calls   int                 // the calls so far
	prints  func(string) string // what a question's answer is changed to; nil for none
}

// verbOf is what argv asks its tool to do.
func verbOf(argv []string) string {
	if argv[1] == "--user" {
		return argv[2]
	}
	return argv[1]
}

func (m *moving) run(ctx context.Context, argv []string) ([]byte, int, error) {
	verb := verbOf(argv)
	if m.calls++; m.calls == m.cut || verb == m.cutAt {
		panic(cutShort{})
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, fmt.Errorf("the caller's context: %w", err)
	}
	disk, _ := os.ReadFile(m.path)
	bad := m.refuses != "" && strings.Contains(string(disk), m.refuses)
	if verb == "bootstrap" && bad {
		m.ran = append(m.ran, slices.Clone(argv))
		if m.silent {
			return nil, 0, nil
		}
		return []byte("Bootstrap failed: 5: Input/output error"), 5, nil
	}
	before := m.pid
	out, code, err := m.system.run(ctx, argv)
	if code != 0 || err != nil {
		return out, code, err
	}
	answer := string(out)
	switch verb {
	case "daemon-reload":
		m.other = false
		if m.read = string(disk); bad {
			m.load = "bad-setting"
		}
	case "bootstrap":
		m.read = string(disk)
		m.spawn()
		m.started = m.read
	case "restart", "start":
		if m.pid != before {
			m.started = m.read
		}
	case "print":
		if program, err := plistProgram(m.read); err == nil {
			answer = strings.TrimSuffix(answer, "}") + "\tprogram = " + program[0] + "\n}"
		}
	case "show":
		if slices.ContainsFunc(argv, func(a string) bool { return strings.Contains(a, "NeedDaemonReload") }) {
			reread := "no"
			if m.other || m.read != string(disk) {
				reread = "yes"
			}
			answer += "NeedDaemonReload=" + reread + "\n"
		}
		if slices.Contains(argv, "ExecStart") {
			answer = ""
			if held, err := execStart(m.read); err == nil {
				answer = "ExecStart={ path=" + held[0] + " ; argv[]=" + strings.Join(held, " ") + " ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }\n"
			}
		}
	}
	if m.prints != nil {
		answer = m.prints(answer)
	}
	return []byte(answer), 0, nil
}

// moveCase is a service of one system's fake, installed from from, and the plan to move it to.
type moveCase struct {
	h        host
	from, to Plan
	sys      *moving
	bundled  string // to's program
}

// newMove is a service that starts a link to a plain program, installed, and running or stopped, and
// to is the same service with the file in an app bundle. The pids of its programs are past any a system
// gives, so none is a real process's.
func newMove(t *testing.T, goos string, ran bool, restart Policy) moveCase {
	t.Helper()
	dir, units := t.TempDir(), t.TempDir()
	plain, link := filepath.Join(dir, "app"), filepath.Join(dir, "link")
	c := moveCase{h: hostOf(goos, units), bundled: filepath.Join(dir, "App.app", "Contents", "MacOS", "App")}
	c.h.waits = waits{pause: time.Millisecond, bound: 20 * time.Millisecond}
	c.h.mountKind = func(path string) (string, error) {
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("the fake's mount: %w", err)
		}
		return "apfs", nil
	}
	if err := os.MkdirAll(filepath.Dir(c.bundled), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, program := range []string{plain, c.bundled} {
		if err := os.WriteFile(program, []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(plain, link); err != nil {
		t.Fatal(err)
	}
	name := map[string]string{"linux": "app", "darwin": "com.example.app"}[goos]
	var err error
	if c.from, err = render(c.h, Description{Name: name, Argv: []string{link, "serve"}, Restart: restart}); err != nil {
		t.Fatal(err)
	}
	if c.to, err = render(c.h, Description{Name: name, Argv: []string{c.bundled, "serve"}, Restart: restart}); err != nil {
		t.Fatal(err)
	}
	path := c.from.Files[0].Path
	c.sys = &moving{system: &system{goos: goos, files: []string{path}, spawns: 1 << 30}, path: path}
	if err := install(t.Context(), c.h, c.from, c.sys.run); err != nil {
		t.Fatal(err)
	}
	if goos == "linux" {
		c.sys.spawn() // enable --now starts it
	}
	if !ran {
		if err := stop(t.Context(), c.h, c.from, c.sys.run); err != nil {
			t.Fatal(err)
		}
	}
	c.sys.ran, c.sys.calls = nil, 0
	return c
}

// move is Move of the case, and whether the fake ended its caller.
func (c moveCase) move(ctx context.Context, from, to Plan) (moved, cut bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			if _, cut = r.(cutShort); !cut {
				panic(r)
			}
		}
	}()
	moved, err = move(ctx, c.h, from, to, c.sys.run)
	return moved, false, err
}

// is fails the test unless the service is p's, on disk and as the system holds it, runs exactly when
// ran, and has no other file beside its own.
func (c moveCase) is(t *testing.T, step string, p Plan, ran bool) {
	t.Helper()
	if b, err := os.ReadFile(c.sys.path); err != nil || string(b) != p.Files[0].Body {
		t.Errorf("%s: the file holds\n%s(%v)\nwant\n%s", step, b, err, p.Files[0].Body)
	}
	if got := c.files(t); !slices.Equal(got, []string{filepath.Base(c.sys.path)}) {
		t.Errorf("%s: the folder holds %q, want the service's file alone", step, got)
	}
	holds := c.sys.goos == "linux" || slices.Contains(c.sys.labels, p.Name)
	if c.sys.goos == "darwin" && holds != ran {
		t.Errorf("%s: launchd holds the label: %t, want %t", step, holds, ran)
	}
	if holds && c.sys.read != p.Files[0].Body {
		t.Errorf("%s: the system holds\n%s\nwant\n%s", step, c.sys.read, p.Files[0].Body)
	}
	if runs := c.sys.pid != 0; runs != ran {
		t.Errorf("%s: the program runs: %t, want %t", step, runs, ran)
	}
}

// files is the names in the folder of the service's file.
func (c moveCase) files(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(c.sys.path))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// asked fails the test unless every call of the tool since the last reset was a question.
func (c moveCase) asked(t *testing.T, step string) {
	t.Helper()
	for _, argv := range c.sys.ran {
		if !slices.Contains([]string{"show", "print", "print-disabled"}, verbOf(argv)) {
			t.Errorf("%s ran %q, want questions alone", step, argv)
		}
	}
}

// marked is whether the mark of a Move cut short is there.
func (c moveCase) marked() bool {
	_, err := os.Lstat(markOf(c.to))
	return err == nil
}

// bothSystems are the systems whose services Move moves.
func bothSystems() []string { return []string{"linux", "darwin"} }

// TestAMovedServiceRunsFromTheNewPlaceAndOnlyIfItRan: on the fakes of systemd and launchd, a service
// that starts a link to a plain program is moved to a file in an app bundle and back, running and
// stopped. Each move runs exactly these argv, in order: on Linux the show of its state, daemon-reload
// and, of a running one alone, one restart; on macOS the questions, and of a running one alone the
// bootout, the question whether the label is gone, and the bootstrap; and on both the questions at the
// end. The file on disk and the one the system holds are then the new ones, the program runs when it
// ran, under another pid, and not when it was stopped, and no file is left beside the service's. A move
// to where the service is already is false, with questions alone run and the same pid.
//
// What it costs when this fails: a service that ran is down after a move, one a person stopped runs, or
// the system goes on starting the program at its old place.
func TestAMovedServiceRunsFromTheNewPlaceAndOnlyIfItRan(t *testing.T) {
	t.Parallel()
	const label = "gui/501/com.example.app"
	ctl := func(args ...string) []string { return append([]string{"systemctl", "--user"}, args...) }
	look := ctl("show", "-p", "LoadState,UnitFileState,ActiveState,MainPID,NeedDaemonReload", "app.service")
	show := ctl("show", "-p", "LoadState,UnitFileState,ActiveState", "app.service")
	reload := ctl("daemon-reload")
	lprint, ldis := []string{"launchctl", "print", label}, []string{"launchctl", "print-disabled", "gui/501"}
	want := map[string]map[bool][][]string{
		"linux": {
			true:  {look, reload, ctl("restart", "app.service"), show},
			false: {look, reload, show},
		},
		"darwin": {
			true: {lprint, ldis, lprint, {"launchctl", "bootout", label}, lprint, lprint,
				{"launchctl", "bootstrap", "gui/501", "<file>"}, lprint},
			false: {lprint, ldis, lprint, lprint, ldis},
		},
	}
	for _, goos := range bothSystems() {
		for _, ran := range []bool{true, false} {
			c := newMove(t, goos, ran, RestartAlways)
			for _, way := range []struct {
				name     string
				from, to Plan
			}{{"there", c.from, c.to}, {"back", c.to, c.from}} {
				step := goos + ", " + way.name
				c.sys.ran = nil
				before := c.sys.pid
				moved, _, err := c.move(t.Context(), way.from, way.to)
				if err != nil || !moved {
					t.Fatalf("%s, running %t: Move gave %t, %v; want true", step, ran, moved, err)
				}
				c.is(t, step, way.to, ran)
				if ran && c.sys.pid == before {
					t.Errorf("%s: the program is still the pid %d", step, before)
				}
				got := slices.Clone(c.sys.ran)
				for i := range got {
					got[i] = slices.Clone(got[i])
					for j := range got[i] {
						got[i][j] = strings.ReplaceAll(got[i][j], c.sys.path, "<file>")
					}
				}
				if !slices.EqualFunc(got, want[goos][ran], slices.Equal) {
					t.Errorf("%s, running %t: Move ran\n%q\nwant\n%q", step, ran, got, want[goos][ran])
				}
				c.sys.ran = nil
				before = c.sys.pid
				if moved, _, err := c.move(t.Context(), way.from, way.to); err != nil || moved || c.sys.pid != before {
					t.Errorf("%s, again: Move gave %t, %v, and the pid %d; want false and %d", step, moved, err, c.sys.pid, before)
				}
				c.asked(t, step+", again")
			}
		}
	}
}

// TestAMoveCutAtAnyStepIsFinishedByTheSameCall: on the fakes of systemd and launchd, a Move of a
// running and of a stopped service whose caller ends before each call of the tool in turn leaves one
// whole file, the old one or the new one, at the service's path; and the same call again, and one whose
// from is what Stored then gives, each finish the move: the service is the new plan's, runs exactly when
// it ran before the first call, and no mark is left. So does the same call after one cut with only the
// mark left to remove, which on macOS restarts nothing.
//
// What it costs when this fails: a computer that goes down in a move leaves a service that never
// starts again, a file no system can read, or one a person had stopped running.
func TestAMoveCutAtAnyStepIsFinishedByTheSameCall(t *testing.T) {
	t.Parallel()
	cuts := 0
	for _, goos := range bothSystems() {
		for _, ran := range []bool{true, false} {
			whole := newMove(t, goos, ran, RestartAlways)
			if _, _, err := whole.move(t.Context(), whole.from, whole.to); err != nil {
				t.Fatal(err)
			}
			for n := 1; n <= whole.sys.calls; n++ {
				for _, again := range []string{"the same call", "a call from Stored's plan"} {
					c := newMove(t, goos, ran, RestartAlways)
					c.sys.cut = n
					at := goos + ", cut before call " + strings.Join(whole.sys.ran[n-1], " ") + ", " + again
					if _, cut, err := c.move(t.Context(), c.from, c.to); !cut {
						t.Fatalf("%s: Move was not cut (%v)", at, err)
					}
					cuts++
					disk, err := os.ReadFile(c.sys.path)
					if err != nil || string(disk) != c.from.Files[0].Body && string(disk) != c.to.Files[0].Body {
						t.Fatalf("%s: the file holds %q (%v), want the old one or the new one whole", at, disk, err)
					}
					from := c.from
					if again != "the same call" {
						if from, err = stored(c.h, strings.TrimSuffix(c.from.Name, ".service"), User); err != nil {
							t.Fatalf("%s: Stored: %v", at, err)
						}
					}
					done := string(disk) == c.to.Files[0].Body && !c.marked()
					moved, _, err := c.move(t.Context(), from, c.to)
					if err != nil || !moved && !done {
						t.Errorf("%s: Move gave %t, %v; want true", at, moved, err)
					}
					c.is(t, at, c.to, ran)
				}
			}
		}
		c := newMove(t, goos, true, RestartAlways)
		if _, _, err := c.move(t.Context(), c.from, c.to); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(markOf(c.to), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		pid := c.sys.pid
		if moved, _, err := c.move(t.Context(), c.from, c.to); err != nil || !moved {
			t.Errorf("%s, cut before the mark is removed: Move gave %t, %v; want true", goos, moved, err)
		}
		c.is(t, goos+", cut before the mark is removed", c.to, true)
		if goos == "darwin" && c.sys.pid != pid {
			t.Errorf("a Move with the mark alone to remove restarted the program, %d to %d", pid, c.sys.pid)
		}
	}
	if cuts != 2*(4+3+8+5) {
		t.Fatalf("cut %d moves, want 40", cuts)
	}
}

// TestAMoveWhoseContextEndsOrWhoseLabelIsStillHeldIsFinishedByTheSameCall: a Move whose ctx ends once
// launchctl bootout or systemctl daemon-reload has run is an error that matches ctx's own, and one
// whose label launchd still holds when the wait ends is ErrStillHeld with the old plist on disk. Each
// starts nothing more and keeps the mark, and the same call then has the service run from the new
// place.
//
// What it costs when this fails: a program that is slow to end is left down after a move, and the same
// call takes it for one that was stopped.
func TestAMoveWhoseContextEndsOrWhoseLabelIsStillHeldIsFinishedByTheSameCall(t *testing.T) {
	t.Parallel()
	for goos, last := range map[string]string{"linux": "daemon-reload", "darwin": "bootout"} {
		c := newMove(t, goos, true, RestartAlways)
		ctx, cancel := context.WithCancel(t.Context())
		spawns := c.sys.spawns
		moved, err := move(ctx, c.h, c.from, c.to, func(ctx context.Context, argv []string) ([]byte, int, error) {
			out, code, err := c.sys.run(ctx, argv)
			if verbOf(argv) == last {
				cancel()
			}
			return out, code, err
		})
		cancel()
		if moved || !errors.Is(err, context.Canceled) || !c.marked() || c.sys.spawns != spawns {
			t.Errorf("%s, ctx ended after %s: Move gave %t, %v, with the mark there: %t, and %d starts; want false, ctx's error, the mark and none", goos, last, moved, err, c.marked(), c.sys.spawns-spawns)
		}
		if moved, _, err := c.move(t.Context(), c.from, c.to); err != nil || !moved {
			t.Errorf("%s, after a ctx that ended: Move gave %t, %v; want true", goos, moved, err)
		}
		c.is(t, goos+", after a ctx that ended", c.to, true)
	}

	c := newMove(t, "darwin", true, RestartAlways)
	c.sys.slow = -1
	moved, _, err := c.move(t.Context(), c.from, c.to)
	disk, rerr := os.ReadFile(c.sys.path)
	if moved || !errors.Is(err, ErrStillHeld) || !c.marked() || rerr != nil || string(disk) != c.from.Files[0].Body {
		t.Errorf("a label still held: Move gave %t, %v, with the mark there: %t, and the file\n%s(%v)\nwant false, ErrStillHeld, the mark and the old plist", moved, err, c.marked(), disk, rerr)
	}
	c.sys.slow, c.sys.going, c.sys.labels, c.sys.pid = 0, nil, nil, 0 // the program has ended
	if moved, _, err := c.move(t.Context(), c.from, c.to); err != nil || !moved {
		t.Errorf("once the label is gone: Move gave %t, %v; want true", moved, err)
	}
	c.is(t, "once the label is gone", c.to, true)
}

// TestAPlaceTheSystemDoesNotTakeLeavesTheServiceAsItWas: a Move to a file systemd or launchd will not
// load is an error and false, and the old file is back on disk and in the system, the service runs
// again from it when it ran and not when it was stopped, and no mark is left. When the old one cannot
// be started again either, the error says both, the old file is on disk and the mark stays, and the
// same call, once the system takes them, has the service run from the new place. When the new one was
// started and the question after it fails, the old one is put back and runs too: on macOS the label
// launchd holds by the new plist is booted out first. A bootstrap that exits 0 with the label not held
// afterwards is one that did not take the plist, the new one or the old.
//
// What it costs when this fails: a move that cannot be made takes the service down, and nothing says
// that it is down.
func TestAPlaceTheSystemDoesNotTakeLeavesTheServiceAsItWas(t *testing.T) {
	t.Parallel()
	for _, r := range []struct {
		goos   string
		ran    bool
		silent bool
	}{{"linux", true, false}, {"linux", false, false}, {"darwin", true, false}, {"darwin", true, true}} {
		c := newMove(t, r.goos, r.ran, RestartAlways)
		c.sys.refuses, c.sys.silent = c.bundled, r.silent
		if moved, _, err := c.move(t.Context(), c.from, c.to); err == nil || moved {
			t.Errorf("%s, running %t, a bootstrap that exits 0: %t: Move gave %t, %v; want false and an error", r.goos, r.ran, r.silent, moved, err)
		}
		c.is(t, fmt.Sprintf("%s, refused, a bootstrap that exits 0: %t", r.goos, r.silent), c.from, r.ran)
	}
	for goos, verb := range map[string]string{"linux": "restart", "darwin": "bootstrap"} {
		c := newMove(t, goos, true, RestartAlways)
		unread, failed := errors.New("the question got no answer"), false
		moved, err := move(t.Context(), c.h, c.from, c.to, func(ctx context.Context, argv []string) ([]byte, int, error) {
			if n := len(c.sys.ran); !failed && n > 0 && verbOf(c.sys.ran[n-1]) == verb {
				failed = true
				return nil, 0, unread
			}
			return c.sys.run(ctx, argv)
		})
		if !failed || moved || !errors.Is(err, unread) || strings.Contains(err.Error(), "was not started again") {
			t.Errorf("%s, no answer after the start: Move gave %t, %v; want false and that error alone", goos, moved, err)
		}
		c.is(t, goos+", no answer after the start", c.from, true)
	}
	for name, refuse := range map[string]func(*moving){
		"linux":                            func(m *moving) { m.fail = map[string]int{"restart": 5} },
		"darwin":                           func(m *moving) { m.fail = map[string]int{"bootstrap": 5} },
		"darwin, a bootstrap that exits 0": func(m *moving) { m.refuses, m.silent = "serve", true },
	} {
		goos, _, _ := strings.Cut(name, ",")
		c := newMove(t, goos, true, RestartAlways)
		refuse(c.sys)
		moved, _, err := c.move(t.Context(), c.from, c.to)
		disk, rerr := os.ReadFile(c.sys.path)
		if err == nil || !strings.Contains(err.Error(), "was not started again") || moved || !c.marked() || rerr != nil || string(disk) != c.from.Files[0].Body {
			t.Errorf("%s, neither started: Move gave %t, %v, with the mark there: %t, and the file\n%s(%v)\nwant false, an error that says so, the mark and the old file", name, moved, err, c.marked(), disk, rerr)
		}
		c.sys.fail, c.sys.refuses = nil, ""
		if moved, _, err := c.move(t.Context(), c.from, c.to); err != nil || !moved {
			t.Errorf("%s, once the system takes it: Move gave %t, %v; want true", name, moved, err)
		}
		c.is(t, name+", once the system takes it", c.to, true)
	}
}

// TestAServiceNotInstalledOrNotEnabledIsNotMoved: Move of a service that was removed, of one Disable
// turned off, and on macOS of one whose label is on launchd's list of disabled labels, is false with no
// error, runs questions alone and changes no file.
//
// What it costs when this fails: a move brings back a service a person took away or turned off.
func TestAServiceNotInstalledOrNotEnabledIsNotMoved(t *testing.T) {
	t.Parallel()
	for _, goos := range bothSystems() {
		for name, off := range map[string]func(moveCase) error{
			"removed":  func(c moveCase) error { return remove(t.Context(), c.h, c.from, c.sys.run) },
			"disabled": func(c moveCase) error { return disable(t.Context(), c.h, c.from, c.sys.run) },
			"on launchd's list": func(c moveCase) error {
				if goos == "linux" {
					return disable(t.Context(), c.h, c.from, c.sys.run)
				}
				c.sys.off = []string{c.from.Name}
				return nil
			},
		} {
			c := newMove(t, goos, true, RestartAlways)
			if err := off(c); err != nil {
				t.Fatalf("%s, %s: %v", goos, name, err)
			}
			c.sys.ran = nil
			files, pid := c.files(t), c.sys.pid
			disk, _ := os.ReadFile(c.sys.path)
			if moved, _, err := c.move(t.Context(), c.from, c.to); err != nil || moved {
				t.Errorf("%s, %s: Move gave %t, %v; want false", goos, name, moved, err)
			}
			c.asked(t, goos+", "+name)
			after, _ := os.ReadFile(c.sys.path)
			if got := c.files(t); !slices.Equal(got, files) || string(after) != string(disk) || c.sys.pid != pid {
				t.Errorf("%s, %s: the folder holds %q, the file %q and the pid is %d; want %q, %q and %d", goos, name, got, after, c.sys.pid, files, disk, pid)
			}
		}
	}
}

// refusedMove is a Move that is refused, and why.
type refusedMove struct {
	name  string
	goos  string // empty for both
	usage bool   // the refusal is ErrUsage
	set   func(t *testing.T, c *moveCase)
}

// inPlist sets to's plist to one with add in its top dict in place of old.
func inPlist(old, add string) func(*testing.T, *moveCase) {
	return func(t *testing.T, c *moveCase) {
		t.Helper()
		body := strings.Replace(c.to.Files[0].Body, old, add, 1)
		if body == c.to.Files[0].Body {
			t.Fatalf("the plist has no %q:\n%s", old, body)
		}
		c.to.Files = []File{{Path: c.sys.path, Body: body}}
	}
}

// refusedMoves is each Move of a running service that is refused.
func refusedMoves() []refusedMove {
	const load = "<key>RunAtLoad</key><true/>"
	rows := []refusedMove{
		{"another service", "", true, func(_ *testing.T, c *moveCase) { c.from.Name = "x" + c.from.Name }},
		{"another file", "linux", true, func(_ *testing.T, c *moveCase) {
			c.to.Name = "x" + c.to.Name
			c.from.Name = c.to.Name
		}},
		{"a file in another folder", "", true, func(t *testing.T, c *moveCase) {
			t.Helper()
			dir := t.TempDir()
			c.h.folders = append(slices.Clone(c.h.folders), dir)
			c.to.Files = []File{{Path: filepath.Join(dir, filepath.Base(c.sys.path)), Body: c.to.Files[0].Body}}
		}},
		{"a socket", "", true, func(_ *testing.T, c *moveCase) { c.to.Socket = "/run/app.sock" }},
		{"a service that had a socket", "", true, func(_ *testing.T, c *moveCase) { c.from.Socket = "/run/app.sock" }},
		{"a socket unit", "linux", true, func(_ *testing.T, c *moveCase) {
			c.to.Files = append(slices.Clone(c.to.Files), File{Path: filepath.Join(filepath.Dir(c.sys.path), "app.socket"), Body: "[Socket]\nListenStream=/run/app.sock\n"})
		}},
		{"a timer", "linux", true, func(_ *testing.T, c *moveCase) {
			path := filepath.Join(filepath.Dir(c.sys.path), "app.timer")
			c.from = Plan{Name: "app.timer", Files: []File{{Path: path, Body: "[Timer]\nOnCalendar=daily\n"}}}
			c.to = Plan{Name: "app.timer", Files: []File{{Path: path, Body: "[Timer]\nOnCalendar=weekly\n"}}}
		}},
		{"no text to move to", "", true, func(_ *testing.T, c *moveCase) { c.to.Files = []File{{Path: c.sys.path}} }},
		{"no text to go back to", "", true, func(t *testing.T, c *moveCase) {
			t.Helper()
			if err := os.WriteFile(c.sys.path, c.to.Files[0].Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
			c.from.Files = []File{{Path: c.sys.path}}
		}},
		{"no program", "linux", true, func(_ *testing.T, c *moveCase) {
			c.to.Files = []File{{Path: c.sys.path, Body: "[Service]\nType=simple\n"}}
		}},
		{"no program", "darwin", true, inPlist("<key>ProgramArguments</key>", "<key>Other</key>")},
		{"no RunAtLoad", "darwin", true, inPlist(load, "")},
		{"a false RunAtLoad", "darwin", true, inPlist(load, "<key>RunAtLoad</key><false/>")},
		{"two of RunAtLoad", "darwin", true, inPlist(load, load+"<key>RunAtLoad</key><false/>")},
		{"a file changed since", "", false, func(t *testing.T, c *moveCase) {
			t.Helper()
			if err := os.WriteFile(c.sys.path, []byte(c.from.Files[0].Body+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"a program that is not there", "", false, func(t *testing.T, c *moveCase) {
			t.Helper()
			if err := os.Remove(c.bundled); err != nil {
				t.Fatal(err)
			}
		}},
		{"a program that is a folder", "", false, func(t *testing.T, c *moveCase) {
			t.Helper()
			if err := errors.Join(os.Remove(c.bundled), os.Mkdir(c.bundled, 0o700)); err != nil {
				t.Fatal(err)
			}
		}},
		{"a program no one may run", "", false, func(t *testing.T, c *moveCase) {
			t.Helper()
			if err := os.Chmod(c.bundled, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"a log that is a folder", "", true, func(t *testing.T, c *moveCase) { t.Helper(); c.to.Log = t.TempDir() }},
		{"the service's own program", "", false, func(_ *testing.T, c *moveCase) { c.sys.pid = os.Getpid() }},
		{"a caller beneath the service", "", false, func(_ *testing.T, c *moveCase) { c.sys.pid = os.Getppid() }},
		{"a process table that cannot be read", "", false, func(_ *testing.T, c *moveCase) {
			c.h.table = func() (map[int]proc.Proc, error) { return nil, fs.ErrPermission }
		}},
		{"a translocated program", "darwin", true, func(_ *testing.T, c *moveCase) {
			c.h.mountKind = func(path string) (string, error) {
				if path == c.bundled {
					return "nullfs", nil
				}
				return "apfs", nil
			}
		}},
		{"a file system that cannot be read", "darwin", false, func(_ *testing.T, c *moveCase) {
			c.h.mountKind = func(string) (string, error) { return "", fs.ErrPermission }
		}},
		{"a print with no state", "darwin", false, func(_ *testing.T, c *moveCase) {
			c.sys.pid = 0
			c.sys.prints = func(s string) string { return strings.ReplaceAll(s, "\tstate = ", "\tother = ") }
		}},
		{"a show with no MainPID", "linux", false, func(_ *testing.T, c *moveCase) {
			c.sys.prints = func(s string) string { return strings.ReplaceAll(s, "MainPID=", "Other=") }
		}},
		{"a show with no NeedDaemonReload", "linux", false, func(_ *testing.T, c *moveCase) {
			c.sys.prints = func(s string) string { return strings.ReplaceAll(s, "NeedDaemonReload=", "Other=") }
		}},
	}
	for _, event := range []string{"StartInterval", "StartCalendarInterval", "StartOnMount", "WatchPaths", "QueueDirectories", "Sockets", "MachServices", "LaunchEvents"} {
		rows = append(rows, refusedMove{"a " + event, "darwin", true, inPlist(load, load+"<key>"+event+"</key><dict/>")})
	}
	return rows
}

// TestAMoveThatCannotEndWellIsRefusedBeforeAnythingIsWritten: each Move of a running service that Move's
// doc says is refused is false and an error, ErrUsage where the doc says so: two services, two files, a
// socket or a second file, a timer, a plan with no text or no program, on macOS a plist without
// RunAtLoad or with a key launchd starts it by, a file on disk that is neither plan's, a program that is
// not there or cannot be run, a log that is not taken, a caller that is the service's program or beneath
// it, on macOS a program on a mount of the kind nullfs, a process table that cannot be read, and an
// answer of the system's that lacks what Move decides by. Each leaves every file as it was, runs questions alone and
// ends no program. The error of a translocated program says to move the app with Finder.
//
// What it costs when this fails: a move leaves a service with a program that is gone at its next start,
// writes over a file someone changed, or ends the program that makes it halfway through.
func TestAMoveThatCannotEndWellIsRefusedBeforeAnythingIsWritten(t *testing.T) {
	t.Parallel()
	for _, r := range refusedMoves() {
		for _, goos := range bothSystems() {
			if r.goos != "" && r.goos != goos {
				continue
			}
			t.Run(goos+", "+r.name, func(t *testing.T) {
				t.Parallel()
				c := newMove(t, goos, true, RestartAlways)
				r.set(t, &c)
				files, pid := c.files(t), c.sys.pid
				disk, err := os.ReadFile(c.sys.path)
				if err != nil {
					t.Fatal(err)
				}
				moved, _, err := c.move(t.Context(), c.from, c.to)
				if moved || err == nil || errors.Is(err, ErrUsage) != r.usage {
					t.Errorf("Move gave %t, %v; want false and an error, ErrUsage: %t", moved, err, r.usage)
				}
				if r.name == "a translocated program" && (err == nil || !strings.Contains(err.Error(), "with Finder")) {
					t.Errorf("the error does not say what to do: %v", err)
				}
				c.asked(t, "Move")
				after, err := os.ReadFile(c.sys.path)
				if got := c.files(t); err != nil || !slices.Equal(got, files) || string(after) != string(disk) || c.sys.pid != pid {
					t.Errorf("the folder holds %q, the file\n%s(%v)\nand the pid is %d; want %q,\n%s\nand %d", got, after, err, c.sys.pid, files, disk, pid)
				}
			})
		}
	}
}

// TestAStoppedServiceIsMovedToAProgramThatIsNotThereButNeverToATranslocatedOne: Move of a stopped
// service to a program that is not there is true, and nothing starts; on macOS it is refused with
// ErrUsage when the nearest folder that is there is on a mount of the kind nullfs.
//
// What it costs when this fails: a service that is stopped while its app is put in place cannot be
// moved, or one is moved to a place that is gone once the app ends.
func TestAStoppedServiceIsMovedToAProgramThatIsNotThereButNeverToATranslocatedOne(t *testing.T) {
	t.Parallel()
	for _, goos := range bothSystems() {
		c := newMove(t, goos, false, RestartAlways)
		if err := os.Remove(c.bundled); err != nil {
			t.Fatal(err)
		}
		if goos == "darwin" {
			kindAt := c.h.mountKind
			c.h.mountKind = func(path string) (string, error) {
				if path == filepath.Dir(c.bundled) {
					return "nullfs", nil
				}
				return kindAt(path)
			}
			if moved, _, err := c.move(t.Context(), c.from, c.to); moved || !errors.Is(err, ErrUsage) {
				t.Errorf("%s, translocated: Move gave %t, %v; want false and ErrUsage", goos, moved, err)
			}
			c.is(t, goos+", translocated", c.from, false)
			c.h.mountKind = kindAt
		}
		if moved, _, err := c.move(t.Context(), c.from, c.to); err != nil || !moved {
			t.Errorf("%s: Move gave %t, %v; want true", goos, moved, err)
		}
		c.is(t, goos, c.to, false)
	}
}

// TestAServiceStoppedAfterACutMoveIsNotStartedByTheNext: a Move cut with the new file on disk and the
// service still to be started leaves its mark, and Stop, Disable and Remove each remove it, so the same
// call again starts nothing.
//
// What it costs when this fails: a service a person stopped or turned off after a move was cut short
// is started by the next one.
func TestAServiceStoppedAfterACutMoveIsNotStartedByTheNext(t *testing.T) {
	t.Parallel()
	for goos, last := range map[string]string{"linux": "restart", "darwin": "bootstrap"} {
		for name, call := range map[string]func(context.Context, host, Plan, Runner) error{"Stop": stop, "Disable": disable, "Remove": remove} {
			c := newMove(t, goos, true, RestartAlways)
			c.sys.cutAt = last
			if _, cut, err := c.move(t.Context(), c.from, c.to); !cut || !c.marked() {
				t.Fatalf("%s: Move was cut: %t (%v), with the mark there: %t; want both", goos, cut, err, c.marked())
			}
			c.sys.cutAt = ""
			if err := call(t.Context(), c.h, c.to, c.sys.run); err != nil {
				t.Errorf("%s, %s after the cut: %v", goos, name, err)
			}
			if c.marked() {
				t.Errorf("%s, %s after the cut leaves the mark", goos, name)
			}
			spawns := c.sys.spawns
			if _, _, err := c.move(t.Context(), c.from, c.to); err != nil || c.sys.spawns != spawns {
				t.Errorf("%s, Move after %s gave %v and started %d programs, want none", goos, name, err, c.sys.spawns-spawns)
			}
		}
	}
}

// TestAServiceBroughtUpAfterACutMoveIsNotStartedByALaterOne: after a Move cut with the service still to
// be started, a Restart, and on macOS an Install or a Start, that goes through removes the mark, so once
// the system's own tool has stopped the service the same Move starts nothing. One that fails leaves the
// mark, and so do Enable, and on Linux an Install and a Start, which leave the program of the old place
// running; the same Move then has the service run from the new place.
//
// What it costs when this fails: a service that was put right by hand after a cut, and has ended since,
// is started by a later release's move, or one runs on from its old place with nothing to say so.
func TestAServiceBroughtUpAfterACutMoveIsNotStartedByALaterOne(t *testing.T) {
	t.Parallel()
	type call = func(context.Context, host, Plan, Runner) error
	calls := map[string]call{"Install": install, "Start": start, "Restart": restart, "Enable": enable}
	for goos, last := range map[string]string{"linux": "restart", "darwin": "bootstrap"} {
		halt := map[string][]string{"linux": {"systemctl", "--user", "stop", "app.service"}, "darwin": {"launchctl", "bootout", "gui/501/com.example.app"}}[goos]
		for name, bring := range calls {
			c := newMove(t, goos, true, RestartAlways)
			c.sys.cutAt = last
			if _, cut, err := c.move(t.Context(), c.from, c.to); !cut || !c.marked() {
				t.Fatalf("%s: Move was cut: %t (%v), with the mark there: %t; want both", goos, cut, err, c.marked())
			}
			c.sys.cutAt = ""
			if name != "Enable" {
				c.sys.fail = map[string]int{last: 5, "start": 5, "enable": 5}
				if err := bring(t.Context(), c.h, c.to, c.sys.run); err == nil || !c.marked() {
					t.Errorf("%s, a %s that fails gave %v, with the mark there: %t; want an error and the mark", goos, name, err, c.marked())
				}
				c.sys.fail = nil
			}
			if err := bring(t.Context(), c.h, c.to, c.sys.run); err != nil {
				t.Fatalf("%s, %s after the cut: %v", goos, name, err)
			}
			keeps := name == "Enable" || goos == "linux" && name != "Restart"
			if c.marked() != keeps {
				t.Errorf("%s, after %s the mark is there: %t, want %t", goos, name, c.marked(), keeps)
			}
			if !keeps {
				if _, _, err := c.sys.run(t.Context(), halt); err != nil {
					t.Fatal(err)
				}
			}
			if _, _, err := c.move(t.Context(), c.from, c.to); err != nil {
				t.Errorf("%s, Move after %s: %v", goos, name, err)
			}
			c.is(t, goos+", Move after "+name, c.to, keeps)
		}
	}
}

// TestAServiceBroughtUpAfterACutBeforeTheReloadRunsFromTheNewPlace: on the fake of systemd, after a Move
// cut with the new file on disk and systemd's reload still to come, a Restart, and a Stop and then a
// Start, each have the service run from the new place, with no mark left; once another program has
// reloaded systemd the same Move is false and restarts nothing. When that reload fails, Restart and Stop
// are an error and leave the mark, Restart with the program running on and Stop with it ended. With no
// mark neither runs a reload.
//
// What it costs when this fails: a service that a person restarted after a cut runs on from its old
// place, every later Move takes it for one that was moved, and nothing says so.
func TestAServiceBroughtUpAfterACutBeforeTheReloadRunsFromTheNewPlace(t *testing.T) {
	t.Parallel()
	for name, calls := range map[string][]func(context.Context, host, Plan, Runner) error{"Restart": {restart}, "Stop and Start": {stop, start}} {
		c := newMove(t, "linux", true, RestartAlways)
		c.sys.cutAt = "daemon-reload"
		if _, cut, err := c.move(t.Context(), c.from, c.to); !cut || !c.marked() {
			t.Fatalf("Move was cut: %t (%v), with the mark there: %t; want both", cut, err, c.marked())
		}
		c.sys.cutAt = ""
		pid := c.sys.pid
		if name != "Restart" {
			pid = 0
		}
		c.sys.fail = map[string]int{"daemon-reload": 1}
		if err := calls[0](t.Context(), c.h, c.to, c.sys.run); err == nil || !c.marked() || c.sys.pid != pid {
			t.Errorf("%s, a reload that fails: %v, with the mark there: %t, and the pid %d; want an error, the mark and %d", name, err, c.marked(), c.sys.pid, pid)
		}
		c.sys.fail = nil
		for _, call := range calls {
			if err := call(t.Context(), c.h, c.to, c.sys.run); err != nil {
				t.Fatalf("%s after the cut: %v", name, err)
			}
		}
		if c.sys.started != c.to.Files[0].Body {
			t.Errorf("%s after the cut started the program by\n%s\nwant\n%s", name, c.sys.started, c.to.Files[0].Body)
		}
		if _, _, err := c.sys.run(t.Context(), []string{"systemctl", "--user", "daemon-reload"}); err != nil {
			t.Fatal(err)
		}
		pid = c.sys.pid
		if moved, _, err := c.move(t.Context(), c.from, c.to); err != nil || moved || c.sys.pid != pid {
			t.Errorf("Move after %s and a reload gave %t, %v, and the pid %d; want false and %d", name, moved, err, c.sys.pid, pid)
		}
		c.is(t, "Move after "+name, c.to, true)
		c.sys.ran = nil
		for _, call := range calls {
			if err := call(t.Context(), c.h, c.to, c.sys.run); err != nil {
				t.Fatalf("%s with no mark: %v", name, err)
			}
		}
		if slices.ContainsFunc(c.sys.ran, func(argv []string) bool { return verbOf(argv) == "daemon-reload" }) {
			t.Errorf("%s with no mark ran %q, want no reload", name, c.sys.ran)
		}
	}
}

// TestAFilePutInPlaceWithNoMoveIsLoadedByOne: with to's file on disk already and the system still
// running the service from the old one, and no mark, Move is true and the service runs from the new
// place.
//
// What it costs when this fails: a file another program wrote is taken for one the system holds, and
// the old program runs on until the next login.
func TestAFilePutInPlaceWithNoMoveIsLoadedByOne(t *testing.T) {
	t.Parallel()
	for _, goos := range bothSystems() {
		c := newMove(t, goos, true, RestartAlways)
		if err := os.WriteFile(c.sys.path, c.to.Files[0].Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		if moved, _, err := c.move(t.Context(), c.from, c.to); err != nil || !moved {
			t.Errorf("%s: Move gave %t, %v; want true", goos, moved, err)
		}
		c.is(t, goos, c.to, true)
	}
}

// TestAReloadSystemdWaitsForRestartsNoServiceThatIsMovedAlready: on the fake of systemd, a service that is
// to's already, while systemd says that a reload is needed, is not restarted by Move, which is false: when
// the enable of another unit waits for the reload, and when to's file was put on disk by hand with the
// program the same and another argument. Move runs two questions, one daemon-reload and a question, and
// systemd then holds the file on disk; a stopped service stays stopped. When systemd refuses that file,
// Move is an error, and so is the same call again, with the file as it was and nothing restarted.
//
// What it costs when this fails: a move made at each start of an app restarts a service that is well,
// whenever another program sets a unit to start at login.
func TestAReloadSystemdWaitsForRestartsNoServiceThatIsMovedAlready(t *testing.T) {
	t.Parallel()
	for _, ran := range []bool{true, false} {
		for name, wait := range map[string]func(*moveCase) error{
			"another unit's enable": func(c *moveCase) error { c.sys.other = true; return nil },
			"another argument": func(c *moveCase) error {
				to, err := render(c.h, Description{Name: "app", Argv: []string{c.bundled, "serve", "again"}, Restart: RestartAlways})
				if err != nil {
					return err
				}
				c.to = to
				return os.WriteFile(c.sys.path, to.Files[0].Bytes(), 0o600)
			},
			"a file systemd refuses": func(c *moveCase) error {
				c.sys.refuses = "Type=oneshot" // with Restart=always
				body := c.to.Files[0].Body + "\n[Service]\nType=oneshot\n"
				c.to.Files = []File{{Path: c.sys.path, Body: body}}
				return os.WriteFile(c.sys.path, []byte(body), 0o600)
			},
		} {
			refused := name == "a file systemd refuses"
			c := newMove(t, "linux", ran, RestartAlways)
			if _, _, err := c.move(t.Context(), c.from, c.to); err != nil {
				t.Fatal(err)
			}
			if err := wait(&c); err != nil {
				t.Fatal(err)
			}
			c.sys.ran = nil
			pid := c.sys.pid
			moved, _, err := c.move(t.Context(), c.from, c.to)
			if (err != nil) != refused || moved || c.sys.pid != pid {
				t.Errorf("%s, running %t: Move gave %t, %v, and the pid %d; want false, an error: %t, and %d", name, ran, moved, err, c.sys.pid, refused, pid)
			}
			var verbs []string
			for _, argv := range c.sys.ran {
				verbs = append(verbs, verbOf(argv))
			}
			if want := []string{"show", "show", "daemon-reload", "show"}; !slices.Equal(verbs, want) {
				t.Errorf("%s, running %t: Move ran %q, want %q", name, ran, verbs, want)
			}
			if moved, _, err := c.move(t.Context(), c.from, c.to); (err != nil) != refused || moved || c.sys.pid != pid {
				t.Errorf("%s, running %t, again: Move gave %t, %v, and the pid %d; want false, an error: %t, and %d", name, ran, moved, err, c.sys.pid, refused, pid)
			}
			c.is(t, name, c.to, ran)
		}
	}
}

// TestAJobWhoseProgramEndedIsStartedOnlyWhereLaunchdWould: on macOS, Move of a label launchd holds with
// no program running starts the program again when the plist's KeepAlive has launchd start it, always or
// after a failure, and otherwise boots the label out and leaves the service stopped with the new plist
// on disk.
//
// What it costs when this fails: a job that did its work and ended is run a second time by a move, or
// one that waits for its next start is left down.
func TestAJobWhoseProgramEndedIsStartedOnlyWhereLaunchdWould(t *testing.T) {
	t.Parallel()
	for _, r := range []struct {
		name    string
		restart Policy
		failed  bool
		runs    bool
	}{
		{"never", RestartNever, false, false},
		{"never, failed", RestartNever, true, false},
		{"always", RestartAlways, false, true},
		{"on failure, ended well", RestartOnFailure, false, false},
		{"on failure, failed", RestartOnFailure, true, true},
	} {
		c := newMove(t, "darwin", true, r.restart)
		c.sys.pid = 0
		if r.failed {
			c.sys.prints = func(s string) string {
				return strings.Replace(s, "\tstate = not running\n", "\tstate = not running\n\tlast exit code = 1\n", 1)
			}
		}
		if moved, _, err := c.move(t.Context(), c.from, c.to); err != nil || !moved {
			t.Errorf("%s: Move gave %t, %v; want true", r.name, moved, err)
		}
		c.is(t, r.name, c.to, r.runs)
	}
}
