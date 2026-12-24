//go:build unix && !linux

package proc

import (
	"errors"
	"os"
	"syscall" //nolint:depguard // arch.ports.23: the group's process starts in a process group of its own by SysProcAttr's Setpgid, which package os does not name
	"testing"
	"time"
)

// TestTheReaperGoesOnUntilNoProcessIsLeft: the reaper kills a group whose first kills reach no process,
// whatever they answer: four refused as macOS refuses a group in which a kill found no live process
// (EPERM), and 150 answered yes, as while a process of the group is held up in its fork. The
// shell's kill is planted for those and sends nothing, then is its own; the group is one process
// that waits on its stdin, and it must end by SIGKILL. A first kill answered that there is no such
// process, in the lower case some shells write, ends the loop: the group's process is not killed.
//
// What it costs when this fails: on macOS a process forked as the reaper's kills land runs on once
// the caller is dead, with nobody left to end it.
func TestTheReaperGoesOnUntilNoProcessIsLeft(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		planted string
		killed  bool
	}{
		"refused": {`kill() { if [ "$n" -lt 5 ]; then echo "kill: Operation not permitted" >&2; return 1; fi; command kill "$@"; }; `, true},
		"held up": {`kill() { [ "$n" -lt 151 ] || command kill "$@"; }; `, true},
		"gone":    {`kill() { if [ "$n" -lt 2 ]; then echo "kill: kill -5 failed: no such process" >&2; return 1; fi; command kill "$@"; }; `, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			waits := &process{Path: "/bin/sh", Args: []string{"sh", "-c", "read -r x; exit 0"}, Stdin: r, SysProcAttr: &syscall.SysProcAttr{Setpgid: true}}
			if err := errors.Join(waits.Start(), r.Close()); err != nil {
				t.Fatal(errors.Join(err, w.Close()))
			}
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				_ = waits.Wait()
			}()
			l, err := newLifeline([]string{"/bin/sh", "-c", c.planted + reaperScript}, false)
			if err == nil {
				err = errors.Join(l.give(waits.Process.Pid), l.release(false))
			}
			// The reaper is over: a process it left reads its stdin's end and exits 0 by itself.
			err = errors.Join(err, w.Close())
			<-ended
			if err != nil {
				t.Fatal(err)
			}
			if s, ok := waits.ProcessState.Sys().(syscall.WaitStatus); !ok || (s.Signal() == syscall.SIGKILL) != c.killed {
				t.Errorf("the group's process once the reaper is over: %v, want it ended by SIGKILL: %t", waits.ProcessState, c.killed)
			}
		})
	}
}

// TestTheReaperOfAGroupAlreadyGoneEndsAtOnce: the reaper, with the system's own shell and kill, is
// given the group of a program that has exited and been reaped, and is over within 3s, where kills
// that go on to their bound take 5s at least. So the system words "no such process" as the script
// reads it.
//
// What it costs when this fails: every reaper whose caller died lives on for seconds after its group
// is gone, killing by a number that another group may take.
func TestTheReaperOfAGroupAlreadyGoneEndsAtOnce(t *testing.T) {
	t.Parallel()
	gone := &process{Path: "/bin/sh", Args: []string{"sh", "-c", "exit 0"}, SysProcAttr: &syscall.SysProcAttr{Setpgid: true}}
	if err := errors.Join(gone.Start(), gone.Wait()); err != nil {
		t.Fatal(err)
	}
	l, err := newLifeline(reaperArgv(), false)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := errors.Join(l.give(gone.Process.Pid), l.release(false)); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took >= 3*time.Second {
		t.Errorf("the reaper of a group already gone was over after %v, want under 3s", took)
	}
}
