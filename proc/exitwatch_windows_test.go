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

// startIdleChild starts a process that does no work and does not end by itself: ping, started
// suspended in the tests' job and never resumed, so it runs no instruction until it is killed.
func startIdleChild(t *testing.T) *process {
	t.Helper()
	job, err := testsJob()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.CommandContext(t.Context(), "ping")
	quiet(c)
	if err := startSuspendedInJob(c, job); err != nil {
		t.Fatal(err)
	}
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
