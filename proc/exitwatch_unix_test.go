//go:build unix

package proc

import "testing"

// untilExited waits until the child pid has exited, leaving it unreaped, where this system can.
func untilExited(t *testing.T, pid int) {
	t.Helper()
	if err := exited(pid); err != nil && exitWaits {
		t.Fatal(err)
	}
}
