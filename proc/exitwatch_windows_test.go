package proc

import (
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
