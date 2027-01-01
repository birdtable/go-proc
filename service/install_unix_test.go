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
)

// macChange is an Install of changed in the place of the service was, on a fake of launchd that holds
// was's label and runs its program.
type macChange struct {
	claim        string
	was, changed Description
	unlisted     bool // was's plist is not on disk, as Disable leaves a label that is held
}

// macChanges is each kind of change: of the program, to a service on demand and back, and over a label
// with no plist.
func macChanges() []macChange {
	other := demandOf(false)
	other.Argv = []string{"/usr/bin/other"}
	return []macChange{
		{"another program", demandOf(false), other, false},
		{"on demand over at login", demandOf(false), demandOf(true), false},
		{"at login over on demand", demandOf(true), demandOf(false), false},
		{"another program over a label with no plist", demandOf(false), other, true},
	}
}

// changing is a macChange under way.
type changing struct {
	h            host
	was, changed Plan
	sys          *moving
}

// under is the change c with was installed, or only held where its plist is gone.
func (c macChange) under(t *testing.T) changing {
	t.Helper()
	h := hostOf("darwin", t.TempDir())
	h.waits = waits{pause: time.Millisecond, bound: 20 * time.Millisecond}
	u := changing{h: h, was: planned(t, h, c.was), changed: planned(t, h, c.changed)}
	u.sys = &moving{system: &system{goos: "darwin"}, path: u.was.Files[0].Path}
	if err := install(t.Context(), h, u.was, u.sys.run); err != nil {
		t.Fatalf("%s: the install before: %v", c.claim, err)
	}
	if c.unlisted {
		if err := os.Remove(u.sys.path); err != nil {
			t.Fatal(err)
		}
	}
	u.sys.ran, u.sys.calls = nil, 0
	return u
}

// install is Install of the changed plan, and whether the fake ended its caller.
func (u changing) install(ctx context.Context, run Runner) (cut bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			if _, cut = r.(cutShort); !cut {
				panic(r)
			}
		}
	}()
	return false, install(ctx, u.h, u.changed, run)
}

// disk is the plist on disk, empty when there is none.
func (u changing) disk(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(u.sys.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return string(b)
}

// held is whether launchd holds the label.
func (u changing) held() bool { return slices.Contains(u.sys.labels, u.was.Name) }

// TestAMacOSInstallCutAtAnyStepIsFinishedByTheSameInstall: on the fake of launchd, an Install of a
// changed plan over a service that launchd holds, whose caller ends before each launchctl call in turn,
// leaves no plist on disk but the one launchd holds the label by; and the same Install again succeeds,
// with the changed plist on disk and held. So it is for another program, for a service at login that
// becomes one on demand and the other way, and for a label whose plist Disable removed.
//
// What it costs when this fails: a computer that goes down in an upgrade, or a program that installs its
// own service's new plan and is ended by it, leaves the old program running, and each Install after it
// says that the new one is installed.
func TestAMacOSInstallCutAtAnyStepIsFinishedByTheSameInstall(t *testing.T) {
	t.Parallel()
	cuts := 0
	for _, c := range macChanges() {
		whole := c.under(t)
		if _, err := whole.install(t.Context(), whole.sys.run); err != nil {
			t.Fatalf("%s: %v", c.claim, err)
		}
		for n := 1; n <= whole.sys.calls; n++ {
			cuts++
			u := c.under(t)
			u.sys.cut = n
			at := c.claim + ", cut before call " + strings.Join(whole.sys.ran[n-1], " ")
			if cut, err := u.install(t.Context(), u.sys.run); !cut {
				t.Fatalf("%s: Install was not cut (%v)", at, err)
			}
			if disk := u.disk(t); u.held() && disk != "" && disk != u.sys.read {
				t.Errorf("%s: launchd holds the label by\n%s\nand the plist on disk is\n%s", at, u.sys.read, disk)
			}
			if _, err := u.install(t.Context(), u.sys.run); err != nil {
				t.Errorf("%s: the same Install again: %v", at, err)
			}
			want := u.changed.Files[0].Body
			if disk := u.disk(t); disk != want || !u.held() || u.sys.read != want {
				t.Errorf("%s: after the same Install the plist on disk is\n%s\nand launchd holds the label (%t) by\n%s\nwant both\n%s", at, disk, u.held(), u.sys.read, want)
			}
		}
	}
	if cuts != 4*6 {
		t.Fatalf("cut %d installs, want 24", cuts)
	}
}

// TestAMacOSInstallThatFailsRunsTheOldServiceAgain: on the fake of launchd, an Install of a changed plan
// over a service that runs, whose bootstrap launchd refuses or whose plist cannot be written once the
// label is gone, returns that error, with the old plist on disk and the old program started again from
// it. Where launchd refuses the old plist too, both errors come back and the old plist is on disk. A
// service that was stopped stays stopped, and a label that had no plist leaves none and is not held. The
// same Install then succeeds once nothing is refused.
//
// What it costs when this fails: an upgrade that launchd refuses leaves the person with no service at
// all, or a service they had stopped runs again, or the caller is not told that the old one is down.
func TestAMacOSInstallThatFailsRunsTheOldServiceAgain(t *testing.T) {
	t.Parallel()
	const notAgain = "the service was not started again from the plist before"
	rows := macChanges()
	program, unlisted := rows[0], rows[3]
	for _, r := range []struct {
		claim   string
		change  macChange
		refuses string // what launchd takes no plist with
		locked  bool   // the plist's folder takes no new file once the label is booted out
		stopped bool   // the service was stopped before
		says    []string
		again   bool // the old program runs again
	}{
		{"a plist launchd refuses", program, "/usr/bin/other", false, false, []string{"exited 5"}, true},
		{"a plist that cannot be written", program, "", true, false, []string{"could not be written"}, true},
		{"launchd refuses both plists", program, "ProgramArguments", false, false, []string{"exited 5", notAgain}, false},
		{"a plist launchd refuses, of a stopped service", program, "/usr/bin/other", false, true, []string{"exited 5"}, false},
		{"a plist launchd refuses, over a label with no plist", unlisted, "/usr/bin/other", false, false, []string{"exited 5"}, false},
	} {
		u := r.change.under(t)
		if r.stopped {
			if err := stop(t.Context(), u.h, u.was, u.sys.run); err != nil {
				t.Fatalf("%s: Stop: %v", r.claim, err)
			}
		}
		u.sys.refuses = r.refuses
		before, pid, dir := u.disk(t), u.sys.pid, filepath.Dir(u.sys.path)
		_, err := u.install(t.Context(), func(ctx context.Context, argv []string) ([]byte, int, error) {
			if r.locked && argv[1] == "bootout" {
				if err := os.Chmod(dir, 0o500); err != nil {
					t.Error(err)
				}
			}
			return u.sys.run(ctx, argv)
		})
		if cerr := os.Chmod(dir, 0o700); cerr != nil {
			t.Fatal(cerr)
		}
		for _, says := range r.says {
			if err == nil || !strings.Contains(err.Error(), says) {
				t.Errorf("%s: Install gave %v, want an error that says %q", r.claim, err, says)
			}
		}
		if both := slices.Contains(r.says, notAgain); err != nil && strings.Contains(err.Error(), notAgain) != both {
			t.Errorf("%s: Install gave %v; want it to say that the old service is down: %t", r.claim, err, both)
		}
		if disk := u.disk(t); disk != before {
			t.Errorf("%s: the plist on disk is\n%s\nwant the one before\n%s", r.claim, disk, before)
		}
		if u.held() != r.again || r.again && (u.sys.started != before || u.sys.pid == pid || u.sys.pid == 0) {
			t.Errorf("%s: launchd holds the label: %t, and runs the pid %d, which was %d, by\n%s\nwant it held, and run anew by the plist before: %t", r.claim, u.held(), u.sys.pid, pid, u.sys.started, r.again)
		}
		u.sys.refuses = ""
		if _, err := u.install(t.Context(), u.sys.run); err != nil || u.disk(t) != u.changed.Files[0].Body || !u.held() || u.sys.read != u.changed.Files[0].Body {
			t.Errorf("%s: the same Install, once nothing is refused, gave %v, and launchd holds the label (%t) by\n%s", r.claim, err, u.held(), u.sys.read)
		}
	}
}

// TestAMacOSInstallWhoseContextEndsInTheBootstrapIsFinishedByTheSameInstall: on the fake of launchd, an
// Install of a changed plan whose context ends while launchctl bootstraps the new plist, whether launchd
// took it or not, returns an error that matches the context's and says that the same call finishes it,
// with the new plist on disk. The same Install then has launchd hold the new plist, and an Install of the
// plan before has it hold that one. So it is over the plist before, over a label with no plist, and where
// nothing was installed.
//
// What it costs when this fails: a caller with a time limit is left with the old plist on disk and the
// new program running, and an Install of the old plan says that the old one is installed.
func TestAMacOSInstallWhoseContextEndsInTheBootstrapIsFinishedByTheSameInstall(t *testing.T) {
	t.Parallel()
	rows := macChanges()
	for _, c := range []struct {
		claim  string
		change macChange
		first  bool // nothing is installed before
	}{
		{"over the plist before", rows[0], false},
		{"over a label with no plist", rows[3], false},
		{"where nothing was installed", rows[0], true},
	} {
		for _, taken := range []bool{true, false} {
			for _, back := range []bool{false, true} {
				at := fmt.Sprintf("%s, taken by launchd: %t, then the plan before: %t", c.claim, taken, back)
				u := c.change.under(t)
				if c.first {
					if err := remove(t.Context(), u.h, u.was, u.sys.run); err != nil {
						t.Fatalf("%s: Remove: %v", at, err)
					}
				}
				u.endsInBootstrap(t, at, taken)
				p := u.changed
				if back {
					p = u.was
				}
				err := install(t.Context(), u.h, p, u.sys.run)
				if want := p.Files[0].Body; err != nil || u.disk(t) != want || !u.held() || u.sys.read != want {
					t.Errorf("%s: the next Install gave %v, the plist on disk is\n%s\nand launchd holds the label (%t) by\n%s\nwant both\n%s", at, err, u.disk(t), u.held(), u.sys.read, want)
				}
			}
		}
	}
}

// endsInBootstrap is an Install of the changed plan whose context ends in its first bootstrap, which
// launchd took or did not, and what it is to leave.
func (u changing) endsInBootstrap(t *testing.T, at string, taken bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := u.install(ctx, func(ctx context.Context, argv []string) ([]byte, int, error) {
		if argv[1] != "bootstrap" || ctx.Err() != nil {
			return u.sys.run(ctx, argv)
		}
		if taken {
			if out, code, err := u.sys.run(ctx, argv); code != 0 || err != nil {
				return out, code, err
			}
		}
		cancel()
		return nil, 0, errors.New("signal: killed")
	})
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "the same call finishes it") {
		t.Errorf("%s: Install gave %v, want an error that matches the context's and says that the same call finishes it", at, err)
	}
	if want := u.changed.Files[0].Body; u.disk(t) != want || u.held() != taken {
		t.Errorf("%s: after the cut the plist on disk is\n%s\nand launchd holds the label: %t; want it held: %t, and on disk\n%s", at, u.disk(t), u.held(), taken, want)
	}
}
