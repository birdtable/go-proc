//go:build unix

package proc

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: CPU time is read by getrusage, through x/sys
)

// childrenCPU is getrusage(RUSAGE_CHILDREN)'s user and system time.
func childrenCPU() (time.Duration, error) {
	return rusageCPU(unix.RUSAGE_CHILDREN, "this process's children")
}

// rusageCPU is getrusage(who)'s user and system time; of names who in the error.
func rusageCPU(who int, of string) (time.Duration, error) {
	var ru unix.Rusage
	if err := unix.Getrusage(who, &ru); err != nil {
		return 0, fmt.Errorf("proc: getrusage of %s: %w", of, err)
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano()), nil
}
