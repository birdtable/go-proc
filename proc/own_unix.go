//go:build unix

package proc

import (
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: this process's own CPU time is read by getrusage(RUSAGE_SELF), through x/sys
)

// ownCPU is getrusage(RUSAGE_SELF)'s user and system time.
func ownCPU() (time.Duration, error) {
	return rusageCPU(unix.RUSAGE_SELF, "this process")
}
