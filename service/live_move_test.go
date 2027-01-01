//go:build live && unix

package service

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// liveMove is a made-up service of the user's scope, installed from from and running, whose program
// writes the path it was started by to a file and then sleeps; and to, the same service with the program
// in an app bundle.
type liveMove struct {
	u        loginUnit // its plan is the one the service was last moved to
	from, to Plan
	link     string // from's program, a link to a plain one
	bundled  string // to's program
	wrote    string // the file each run of the program adds a line to
}

// newLiveMove is a liveMove of this system, removed after the test. Its program runs extra before it
// sleeps. It skips the test where the system has no login session, as runningPlan does.
func newLiveMove(t *testing.T, extra string) liveMove {
	t.Helper()
	made, run := runningPlan(t)
	dir := t.TempDir()
	plain := filepath.Join(dir, "app")
	m := liveMove{link: filepath.Join(dir, "link"), bundled: filepath.Join(dir, "App.app", "Contents", "MacOS", "App"), wrote: filepath.Join(dir, "wrote")}
	if err := os.MkdirAll(filepath.Dir(m.bundled), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, program := range []string{plain, m.bundled} {
		if err := os.WriteFile(program, []byte("#!/bin/sh\necho \"$0\" >> '"+m.wrote+"'\n"+extra+"\nexec /bin/sleep 600\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(plain, m.link); err != nil {
		t.Fatal(err)
	}
	h := here()
	h.folders = []string{filepath.Dir(made.Files[0].Path)}
	plan := func(program string) Plan {
		p, err := render(h, Description{Name: strings.TrimSuffix(made.Name, ".service"), Argv: []string{program, "serve"}, Restart: RestartAlways})
		if err != nil {
			t.Fatal(err)
		}
		if h.goos == "linux" {
			// The tests start it more often than the five times in ten seconds systemd allows.
			p.Files[0].Body = "[Unit]\nStartLimitIntervalSec=0\n\n" + p.Files[0].Body
		}
		return p
	}
	m.from, m.to = plan(m.link), plan(m.bundled)
	m.u = loginUnit{p: m.from, run: run}
	installed(t, m.from, run)
	m.runsFrom(t, "Install", m.link, 0)
	return m
}

// runsFrom waits until the service runs a program that is not the pid not and the last line its
// program wrote is program, and gives the pid.
func (m liveMove) runsFrom(t *testing.T, step, program string, not int) int {
	t.Helper()
	pid := m.u.runs(t, step, not)
	var last string
	if !within(20*time.Second, func() bool {
		b, _ := os.ReadFile(m.wrote)
		lines := strings.Fields(string(b))
		if len(lines) > 0 {
			last = lines[len(lines)-1]
		}
		return last == program
	}) {
		t.Fatalf("after %s the program was last started as %s for 20 seconds, want %s", step, last, program)
	}
	return pid
}

// onDisk fails the test unless the service's file is p's and no mark of a Move is beside it.
func (m liveMove) onDisk(t *testing.T, step string, p Plan) {
	t.Helper()
	b, err := os.ReadFile(p.Files[0].Path)
	if err != nil || !bytes.Equal(b, p.Files[0].Bytes()) {
		t.Errorf("after %s the file holds\n%s(%v)\nwant\n%s", step, b, err, p.Files[0].Body)
	}
	if _, err := os.Lstat(markOf(p)); !os.IsNotExist(err) {
		t.Errorf("after %s the mark of a move is there (%v)", step, err)
	}
}

// TestAMadeUpServiceIsMovedIntoAnAppBundleAndBack: built with -tags live, on systemd and launchd
// themselves, a made-up service that runs a link to a plain program is moved to a program in an app
// bundle and back. Each Move is true, the program then runs from the new place under another pid, and
// the same Move again is false and leaves that pid running, on Linux also while systemd waits for a
// reload, as an enable with --no-reload leaves it. Stopped, it is moved with nothing started,
// and Start then runs it from the new place. On macOS, with the other plist put on disk by hand while
// the service runs, Move is true and has it run from there. After Disable, and after Remove, Move is
// false, and changes neither the program that runs nor the folder.
//
// What it costs when this fails: a service is down after it was moved to its app, runs on from its old
// place, or runs though a person stopped it.
func TestAMadeUpServiceIsMovedIntoAnAppBundleAndBack(t *testing.T) {
	t.Parallel()
	m := newLiveMove(t, "")
	pid := m.u.now(t)
	for _, way := range []struct {
		name     string
		from, to Plan
		program  string
	}{{"a Move to the bundle", m.from, m.to, m.bundled}, {"a Move back", m.to, m.from, m.link}} {
		if moved, err := Move(t.Context(), way.from, way.to, m.u.run); err != nil || !moved {
			t.Fatalf("%s gave %t, %v; want true", way.name, moved, err)
		}
		m.u.p = way.to
		pid = m.runsFrom(t, way.name, way.program, pid)
		m.onDisk(t, way.name, way.to)
		if moved, err := Move(t.Context(), way.from, way.to, m.u.run); err != nil || moved {
			t.Fatalf("%s, made again, gave %t, %v; want false", way.name, moved, err)
		}
		if strings.HasSuffix(way.to.Name, ".service") { // systemd
			if out, code, err := m.u.run(t.Context(), []string{"systemctl", "--user", "--no-reload", "reenable", way.to.Name}); err != nil || code != 0 {
				t.Fatalf("systemctl reenable: exit %d, %v: %s", code, err, out)
			}
			out, _, err := m.u.run(t.Context(), []string{"systemctl", "--user", "show", "-p", "NeedDaemonReload,ExecStart", way.to.Name})
			t.Logf("after an enable with no reload systemd says (%v):\n%s", err, out)
			if moved, err := Move(t.Context(), way.from, way.to, m.u.run); err != nil || moved {
				t.Fatalf("%s, made again while a reload waits, gave %t, %v; want false", way.name, moved, err)
			}
		}
		m.u.stays(t, way.name+", made again", pid)
	}

	if err := Stop(t.Context(), m.from, m.u.run); err != nil {
		t.Fatal(err)
	}
	if moved, err := Move(t.Context(), m.from, m.to, m.u.run); err != nil || !moved {
		t.Fatalf("a Move of the stopped service gave %t, %v; want true", moved, err)
	}
	m.u.p = m.to
	m.u.stays(t, "a Move of the stopped service", 0)
	m.onDisk(t, "a Move of the stopped service", m.to)
	if err := Start(t.Context(), m.to, m.u.run); err != nil {
		t.Fatal(err)
	}
	pid = m.runsFrom(t, "a Start of the moved service", m.bundled, 0)

	if here().goos == "darwin" {
		if err := os.WriteFile(m.from.Files[0].Path, m.from.Files[0].Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		if moved, err := Move(t.Context(), m.to, m.from, m.u.run); err != nil || !moved {
			t.Fatalf("a Move to the plist put there by hand gave %t, %v; want true", moved, err)
		}
		m.u.p = m.from
		pid = m.runsFrom(t, "a Move to the plist put there by hand", m.link, pid)
	}

	now, other := m.u.p, m.from
	if now.Files[0].Body == m.from.Files[0].Body {
		other = m.to
	}
	left := func(step string) {
		t.Helper()
		folder := filepath.Dir(now.Files[0].Path)
		before, _ := filepath.Glob(filepath.Join(folder, "*"+now.Name+"*"))
		if moved, err := Move(t.Context(), now, other, m.u.run); err != nil || moved {
			t.Errorf("a Move after %s gave %t, %v; want false", step, moved, err)
		}
		if after, _ := filepath.Glob(filepath.Join(folder, "*"+now.Name+"*")); !slices.Equal(after, before) {
			t.Errorf("a Move after %s left %q in the folder, want %q", step, after, before)
		}
	}
	if err := Disable(t.Context(), now, m.u.run); err != nil {
		t.Fatal(err)
	}
	left("Disable")
	m.u.stays(t, "a Move after Disable", pid)
	if err := Remove(t.Context(), now, m.u.run); err != nil {
		t.Fatal(err)
	}
	left("Remove")
	m.u.stays(t, "a Move after Remove", 0)
}

// TestAMadeUpServiceWhoseMoveIsCutAtAnyStepIsMovedByTheSameCall: built with -tags live, on systemd and
// launchd themselves, a Move of a made-up running service whose caller ends before each call of the
// tool in turn leaves a whole file, the old one or the new one, and the same call again has the service
// run from the new place, with no mark left. The moves go to the app bundle and back by turns.
//
// What it costs when this fails: a computer that goes down in a move leaves a service that is down, and
// the next try takes it for one that was stopped.
func TestAMadeUpServiceWhoseMoveIsCutAtAnyStepIsMovedByTheSameCall(t *testing.T) {
	t.Parallel()
	m := newLiveMove(t, "")
	from, to, program, back := m.from, m.to, m.bundled, m.link
	for n := 1; ; n++ {
		calls, at := 0, ""
		cut := func() (cut bool) {
			defer func() {
				if r := recover(); r != nil {
					if _, cut = r.(cutShort); !cut {
						panic(r)
					}
				}
			}()
			if _, err := Move(t.Context(), from, to, func(ctx context.Context, argv []string) ([]byte, int, error) {
				if calls++; calls == n {
					at = strings.Join(argv, " ")
					panic(cutShort{})
				}
				return m.u.run(ctx, argv)
			}); err != nil {
				t.Fatalf("a Move of %d calls: %v", calls, err)
			}
			return false
		}()
		if !cut {
			if n < 4 {
				t.Fatalf("a Move ran %d calls of the tool, want 4 or more", calls)
			}
			t.Logf("cut before each of %d calls", n-1)
			return
		}
		step := "a Move cut before " + at
		disk, err := os.ReadFile(to.Files[0].Path)
		if err != nil || !bytes.Equal(disk, from.Files[0].Bytes()) && !bytes.Equal(disk, to.Files[0].Bytes()) {
			t.Fatalf("after %s the file holds %q (%v), want the old one or the new one whole", step, disk, err)
		}
		if _, err := Move(t.Context(), from, to, m.u.run); err != nil {
			t.Fatalf("after %s the same call gave %v", step, err)
		}
		m.u.p = to
		m.runsFrom(t, step+", made again,", program, 0)
		m.onDisk(t, step+", made again,", to)
		from, to, program, back = to, from, back, program
	}
}

// TestAMadeUpServiceBroughtUpAfterACutMoveRunsFromTheNewPlace: built with -tags live, on systemd and
// launchd themselves, a Move of a made-up running service is cut with the new file on disk and the
// system still to read it: before the daemon-reload on Linux and before the bootstrap on macOS. A
// Restart, and a Stop and then a Start, each have the program run from the app bundle, with no mark left.
// On Linux systemd is then reloaded as another program would; and the same Move is false and leaves the
// program running under its pid.
//
// What it costs when this fails: a service that a person restarted after a cut runs on from its old
// place, and every later Move takes it for one that was moved.
func TestAMadeUpServiceBroughtUpAfterACutMoveRunsFromTheNewPlace(t *testing.T) {
	t.Parallel()
	for name, calls := range map[string][]func(context.Context, Plan, Runner) error{"Restart": {Restart}, "Stop and Start": {Stop, Start}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newLiveMove(t, "")
			systemd := strings.HasSuffix(m.to.Name, ".service")
			last := "bootstrap"
			if systemd {
				last = "daemon-reload"
			}
			pid := m.u.now(t)
			func() {
				defer func() {
					if r := recover(); r != nil {
						if _, cut := r.(cutShort); !cut {
							panic(r)
						}
					}
				}()
				moved, err := Move(t.Context(), m.from, m.to, func(ctx context.Context, argv []string) ([]byte, int, error) {
					if verbOf(argv) == last {
						panic(cutShort{})
					}
					return m.u.run(ctx, argv)
				})
				t.Fatalf("Move was not cut before %s, and gave %t, %v", last, moved, err)
			}()
			for _, call := range calls {
				if err := call(t.Context(), m.to, m.u.run); err != nil {
					t.Fatalf("%s after the cut: %v", name, err)
				}
			}
			m.u.p = m.to
			pid = m.runsFrom(t, "a cut Move and "+name, m.bundled, pid)
			m.onDisk(t, "a cut Move and "+name, m.to)
			if systemd {
				if out, code, err := m.u.run(t.Context(), []string{"systemctl", "--user", "daemon-reload"}); err != nil || code != 0 {
					t.Fatalf("systemctl daemon-reload: exit %d, %v: %s", code, err, out)
				}
			}
			if moved, err := Move(t.Context(), m.from, m.to, m.u.run); err != nil || moved {
				t.Fatalf("the same Move after %s gave %t, %v; want false", name, moved, err)
			}
			m.u.stays(t, "the same Move after "+name, pid)
		})
	}
}

// TestAMadeUpServiceRunsAgainFromItsOldPlaceWhenTheNewOneIsNotLoaded: built with -tags live, on systemd
// and launchd themselves, a Move of a made-up running service to a file the system will not load, on
// Linux a oneshot with Restart=always and on macOS an agent of the login window's session alone, is
// false and an error, and the old file is on disk, the service runs again from it, and no mark is left.
//
// What it costs when this fails: a move that cannot be made takes the service down.
func TestAMadeUpServiceRunsAgainFromItsOldPlaceWhenTheNewOneIsNotLoaded(t *testing.T) {
	t.Parallel()
	m := newLiveMove(t, "")
	old, bad := "[Install]", "[Service]\nType=oneshot\nRestart=always\n\n[Install]"
	if here().goos == "darwin" {
		old, bad = "<key>RunAtLoad</key>", "<key>LimitLoadToSessionType</key><string>LoginWindow</string>\n<key>RunAtLoad</key>"
	}
	body := strings.Replace(m.to.Files[0].Body, old, bad, 1)
	if body == m.to.Files[0].Body {
		t.Fatalf("the file has no %s:\n%s", old, body)
	}
	to := m.to
	to.Files = []File{{Path: m.to.Files[0].Path, Body: body}}
	pid := m.u.now(t)
	moved, err := Move(t.Context(), m.from, to, m.u.run)
	if err == nil || moved {
		t.Fatalf("a Move to a file the system does not load gave %t, %v; want false and an error", moved, err)
	}
	t.Logf("the system answered: %v", err)
	m.runsFrom(t, "a Move that failed", m.link, pid)
	m.onDisk(t, "a Move that failed", m.from)
}

// TestAMoveMadeBeneathItsOwnServiceIsRefused: built with -tags live, on systemd and launchd themselves,
// a Move made by a program that a made-up service started is an error that says so, with the old file on
// disk, no mark, and the service's program running on under its pid. The service runs this test's own
// binary with the word beneath and what to move, and that run makes the Move and writes what it gave.
//
// What it costs when this fails: a program that moves its own service is ended halfway, and the service
// is down with nothing left to finish the move.
func TestAMoveMadeBeneathItsOwnServiceIsRefused(t *testing.T) {
	t.Parallel()
	if i := slices.Index(os.Args, "beneath"); i > 0 && len(os.Args) == i+5 {
		moveBeneath(t, os.Args[i+1], os.Args[i+2], os.Args[i+3])
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	made, _ := runningPlan(t) // for the folder alone
	out := filepath.Join(t.TempDir(), "out")
	m := newLiveMove(t, "case \"$0\" in */link) '"+self+"' '-test.run=^"+t.Name()+"$' beneath '"+out+"' '"+filepath.Dir(made.Files[0].Path)+"' \"$0\" end;; esac")
	pid := m.u.now(t)
	var got []byte
	if !within(60*time.Second, func() bool {
		got, err = os.ReadFile(out)
		return err == nil
	}) {
		t.Fatalf("the program beneath the service wrote nothing in 60 seconds: %v", err)
	}
	if want := "false the caller is the program of " + m.from.Name; !strings.HasPrefix(string(got), want) {
		t.Errorf("a Move beneath the service gave %q, want %q", got, want)
	}
	m.u.stays(t, "a Move beneath the service", pid)
	m.onDisk(t, "a Move beneath the service", m.from)
}

// moveBeneath moves the service in folder whose program is link to the bundle beside link, as a program
// of that service, and writes what Move gave to out, whole or not at all.
func moveBeneath(t *testing.T, out, folder, link string) {
	t.Helper()
	bundled := filepath.Join(filepath.Dir(link), "App.app", "Contents", "MacOS", "App")
	files, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	h := here()
	h.folders = []string{folder}
	got := "no service has the program " + link
	for _, f := range files {
		name := strings.TrimSuffix(strings.TrimSuffix(f.Name(), ".service"), ".plist")
		from, err := stored(h, name, User)
		if err != nil || len(from.Files) != 1 || !strings.Contains(from.Files[0].Body, link) {
			continue // another test's
		}
		to := from
		to.Files = []File{{Path: from.Files[0].Path, Body: strings.ReplaceAll(from.Files[0].Body, link, bundled)}}
		moved, err := move(t.Context(), h, from, to, realTool("XDG_RUNTIME_DIR=/run/user/"+strconv.Itoa(os.Getuid())))
		got = "false "
		if moved {
			got = "true "
		}
		if err != nil {
			got += err.Error()
		}
		break
	}
	if err := os.WriteFile(out+".part", []byte(got), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(out+".part", out); err != nil {
		t.Fatal(err)
	}
}
