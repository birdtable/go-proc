package proc

import (
	"testing"

	"golang.org/x/sys/windows"
)

// untilExited waits until process pid has exited, by a handle of its own, closed before it returns:
// the caller's handle keeps the process open.
func untilExited(t *testing.T, pid int) {
	t.Helper()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid)) //nolint:gosec // G115: a pid os gave
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck // a handle that only waited
	if _, err := windows.WaitForSingleObject(h, windows.INFINITE); err != nil {
		t.Fatal(err)
	}
}
