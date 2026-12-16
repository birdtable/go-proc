package proc

import (
	"errors"
	"os/exec"
	"testing"
)

// exitedIsNoProcess is whether a process that has exited and is not yet reaped reads as no
// process: on Windows it is, as StartOf reads it, though a handle of it keeps it open.
const exitedIsNoProcess = true

// untilExited waits until process pid has exited, by processEnd's handle of its own, closed before
// it returns: the caller's handle keeps the process open.
func untilExited(t *testing.T, pid int) {
	t.Helper()
	end, err := processEnd(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-end; err != nil {
		t.Fatal(err)
	}
}

// idleChild is a process that waits without work for longer than the test, far lighter than the
// test binary: ping of the loopback, with no console window.
func idleChild(t *testing.T) *process {
	t.Helper()
	c := exec.CommandContext(t.Context(), "ping", "-n", "600", "127.0.0.1")
	quiet(c)
	return c
}

func TestWatchExitsAPidThatOpensAnotherProcessIsNoProcess(t *testing.T) {
	t.Parallel()
	cmd := holdChild(t)
	pid := cmd.Process.Pid
	w, _ := exitWatcher(t)
	// OpenProcess takes a pid's low two bits for none: pid+1 to pid+3 open pid's process, and no
	// process has them, as Windows gives pids in steps of four: StartOf, Attach's hold and Add each
	// find none.
	for d := 1; d <= 3; d++ {
		if _, err := StartOf(pid + d); !errors.Is(err, ErrNoProcess) {
			t.Fatalf("StartOf of pid %d, process %d's plus %d: got %v, want ErrNoProcess", pid+d, pid, d, err)
		}
		if _, err := holdStart(pid + d); !errors.Is(err, ErrNoProcess) {
			t.Fatalf("Attach's hold of pid %d, process %d's plus %d: got %v, want ErrNoProcess", pid+d, pid, d, err)
		}
		if err := w.Add(pid + d); err != nil {
			t.Fatal(err)
		}
		if e := nextExit(t, w, longEnough); e.PID != pid+d || !errors.Is(e.Err, ErrNoProcess) {
			t.Fatalf("pid %d, process %d's plus %d: got %+v, want ErrNoProcess", pid+d, pid, d, e)
		}
	}
}
