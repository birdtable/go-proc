//go:build unix && !aix && !netbsd

package proc

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the test reads its own thread's CPU clock by clock_gettime, through x/sys
)

// threadCPU is the CPU time of the calling thread, by clock_gettime(CLOCK_THREAD_CPUTIME_ID). x/sys
// gives the clock on every Unix but AIX, which has no clock_gettime there, and NetBSD, which has no
// such constant there.
func threadCPU() (time.Duration, error) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_THREAD_CPUTIME_ID, &ts); err != nil {
		return 0, fmt.Errorf("clock_gettime of this thread's CPU clock: %w", err)
	}
	return time.Duration(ts.Nano()), nil
}
