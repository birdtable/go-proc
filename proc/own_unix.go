//go:build unix

package proc

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: this process's own CPU time is read by getrusage(RUSAGE_SELF), through x/sys
)

// ownCPU is getrusage(RUSAGE_SELF)'s user and system time.
func ownCPU() (time.Duration, error) {
	var ru unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &ru); err != nil {
		return 0, fmt.Errorf("proc: getrusage of this process: %w", err)
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano()), nil
}
