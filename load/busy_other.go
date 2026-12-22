//go:build !windows

package load

import (
	"errors"
	"fmt"
)

// sample refuses: Busy reads Windows' counters alone, and Read is the figure elsewhere.
func sample() (cpuTimes, error) {
	return cpuTimes{}, fmt.Errorf("this system's CPU times are not read, on Windows alone: %w", errors.ErrUnsupported)
}
