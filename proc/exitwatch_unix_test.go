//go:build linux || darwin

package proc

import (
	"os/exec"
	"testing"
)

// exitedIsNoProcess is whether a process that has exited and is not yet reaped reads as no
// process: not here, where StartOf reads a zombie as it read the process.
const exitedIsNoProcess = false

// untilExited waits until the child pid has exited, leaving it unreaped.
func untilExited(t *testing.T, pid int) {
	t.Helper()
	if err := exited(pid); err != nil {
		t.Fatal(err)
	}
}

// startIdleChild starts a process that waits without work for longer than the test, far lighter
// than the test binary: sleep.
func startIdleChild(t *testing.T) *process {
	t.Helper()
	c := exec.CommandContext(t.Context(), "sleep", "600")
	if err := startTestProcess(c); err != nil {
		t.Fatal(err)
	}
	return c
}
