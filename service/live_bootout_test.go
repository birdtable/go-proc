//go:build live

package service

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// slowPlan is a plan on macOS for a job launchd runs at load and keeps alive, whose program takes
// seconds over a SIGTERM before it exits, the plist it has once changed, and a wait for its program to
// be ready for that SIGTERM, by a file it writes once its trap is set. The wait takes the file away.
func slowPlan(t *testing.T, seconds int) (p, changed Plan, run Runner, ready func(step string)) {
	t.Helper()
	probe, run := runningPlan(t)
	script := filepath.Join(t.TempDir(), "slow.sh")
	// The loop's sleep is short, as sh runs a trap only once the command it waits for has ended.
	body := "trap 'sleep " + strconv.Itoa(seconds) + "; exit 0' TERM\n: > \"$0.ready\"\nwhile :; do sleep 0.1; done\n"
	if err := os.WriteFile(script, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	p = launchdPlan(probe.Name, filepath.Dir(probe.Files[0].Path), "/bin/sh", script, true)
	changed = p
	changed.Files = []File{{Path: p.Files[0].Path, Body: strings.Replace(p.Files[0].Body, "<key>KeepAlive</key>", "<key>ThrottleInterval</key><integer>11</integer>\n<key>KeepAlive</key>", 1)}}
	if changed.Files[0].Body == p.Files[0].Body {
		t.Fatal("the changed plist is the plan's")
	}
	return p, changed, run, func(step string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			err := os.Remove(script + ".ready")
			if err == nil {
				return
			}
			if !errors.Is(err, os.ErrNotExist) || time.Now().After(deadline) {
				t.Fatalf("%s: the program was not ready for a SIGTERM in 20 seconds: %v", step, err)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// TestLaunchdTakesAPlistOnceItHoldsTheLabelNoMoreOnMacOS: built with -tags live, on macOS, launchctl's
// own answers with no call of the package between them. A job whose program ends at once on SIGTERM,
// five times over, one that takes 3 seconds over it, twice, and one that does not end by itself: its
// bootout exits 0, launchctl print then exits 0 or 113 alone and comes to 113 within the package's
// bound, and a bootstrap run as soon as it does exits 0. Each exit, the text with it and the time
// since the bootout began are logged. On another system it checks nothing.
//
// What it costs when this fails: the wait the package makes after a bootout is not what this macOS
// needs: bootout answers a program that is slow to end with an exit the package returns as a failure,
// a bootstrap is refused though the label is gone, or launchd takes longer than the bound to kill.
func TestLaunchdTakesAPlistOnceItHoldsTheLabelNoMoreOnMacOS(t *testing.T) {
	t.Parallel()
	if here().goos != "darwin" {
		return
	}
	for _, c := range []struct {
		name           string
		seconds, times int
	}{
		{"ends at once", 0, 5},
		{"takes 3 seconds", 3, 2},
		{"does not end by itself", 600, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p, _, run, ready := slowPlan(t, c.seconds)
			installed(t, p, run)
			argv := toolFor("darwin", os.Getuid(), p, nil)
			for i := range c.times {
				ready("run " + strconv.Itoa(i))
				began := time.Now()
				step := func(argv []string) int {
					t.Helper()
					out, code, err := run(context.WithoutCancel(t.Context()), argv)
					if err != nil {
						t.Fatalf("%s could not be run: %v", argv[1], err)
					}
					if argv[1] != "print" {
						t.Logf("run %d: launchctl %s exits %d at %s: %s", i, argv[1], code, time.Since(began).Round(time.Millisecond), bytes.TrimSpace(out))
					}
					return code
				}
				if code := step(argv.halt); code != 0 {
					t.Errorf("run %d: bootout exits %d, want 0", i, code)
				}
				code := step(argv.query)
				for code == 0 && time.Since(began) < 30*time.Second {
					time.Sleep(20 * time.Millisecond)
					code = step(argv.query)
				}
				gone := time.Since(began)
				t.Logf("run %d: launchctl print exits %d at %s", i, code, gone.Round(time.Millisecond))
				if code != 113 || gone > bootoutBound {
					t.Errorf("run %d: print exits %d after %s, want 113 within %s", i, code, gone, bootoutBound)
				}
				if code := step(argv.install); code != 0 {
					t.Fatalf("run %d: a bootstrap once print exits %d exits %d, want 0", i, 113, code)
				}
			}
		})
	}
}

// TestAProgramSlowToEndIsReinstalledStoppedAndRemovedOnMacOS: built with -tags live, on macOS, a unit
// whose program takes 3 seconds over SIGTERM is installed with a changed plist, stopped, started and
// removed, each by one call with no error, and launchd holds no label of it straight after Stop and
// after Remove. On another system it checks nothing.
//
// What it costs when this fails: an upgrade of a program that saves its work before it ends is
// refused by launchd and leaves the program down, as skein's own did before it tried again by itself.
func TestAProgramSlowToEndIsReinstalledStoppedAndRemovedOnMacOS(t *testing.T) {
	t.Parallel()
	if here().goos != "darwin" {
		return
	}
	p, changed, run, ready := slowPlan(t, 3)
	installed(t, p, run)
	query := toolFor("darwin", os.Getuid(), p, nil).query
	for _, s := range []struct {
		name string
		call func(context.Context, Plan, Runner) error
		gone bool // the call leaves launchd with no label of the plan's
	}{
		{"Install of a changed plist", Install, false},
		{"Stop", Stop, true},
		{"Start", Start, false},
		{"Remove", Remove, true},
	} {
		if s.name != "Start" { // each other call ends the program, which is to be in its loop by then
			ready(s.name)
		}
		began := time.Now()
		if err := s.call(t.Context(), changed, run); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		t.Logf("%s took %s", s.name, time.Since(began).Round(time.Millisecond))
		if _, code, err := run(t.Context(), query); err != nil || (code == 113) != s.gone {
			t.Errorf("straight after %s launchctl print exits %d, %v; want 113: %t", s.name, code, err, s.gone)
		}
	}
}
