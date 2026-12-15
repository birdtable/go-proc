package proc

import (
	"fmt"
	"time"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: this process's own CPU time is read by GetProcessTimes of its pseudo-handle, through x/sys
)

// ownCPU is GetProcessTimes' kernel and user time of this process, by its pseudo-handle, which
// needs no open and no close.
func ownCPU() (time.Duration, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &created, &exited, &kernel, &user); err != nil {
		return 0, fmt.Errorf("proc: GetProcessTimes of this process: %w", err)
	}
	return time.Duration(filetimeCount(kernel)+filetimeCount(user)) * 1000, nil
}
