package proc

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: Attach holds its process by a handle that may only query it, which syscall does not open
)

// holdStart holds pid by a handle that may only query it, PROCESS_QUERY_LIMITED_INFORMATION:
// Windows gives no pid again while a handle of its process is open. A pid no process has is
// ErrNoProcess, and any other refusal of OpenProcess wraps os.ErrPermission.
func holdStart(pid int) (startHold, error) { return holdBy(pid, openQuery) }

// holdBy is holdStart, opening the process by open, a test's seam.
func holdBy(pid int, open func(uint32) (windows.Handle, error)) (startHold, error) {
	h, err := open(uint32(pid)) //nolint:gosec // G115: Attach took a pid of 1 or more
	switch {
	case err == nil:
		return handleHold(h), nil
	case errors.Is(err, windows.ERROR_INVALID_PARAMETER):
		return nil, errNoProcess
	}
	return nil, fmt.Errorf("proc: Windows would not open process %d for Attach: %w: %w", pid, os.ErrPermission, err)
}

// openQuery opens process pid with PROCESS_QUERY_LIMITED_INFORMATION alone.
func openQuery(pid uint32) (windows.Handle, error) {
	return windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
}

// handleHold is a handle of the process attached; it has ended once its exit code is set.
type handleHold windows.Handle

func (h handleHold) still() bool { return !exiting(windows.Handle(h)) }

func (h handleHold) release() error { return windows.CloseHandle(windows.Handle(h)) }
