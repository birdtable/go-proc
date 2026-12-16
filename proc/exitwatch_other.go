//go:build !darwin && !dragonfly && !freebsd && !netbsd && !openbsd && !linux && !windows

package proc

import (
	"errors"
	"fmt"
)

// newExitKernel refuses: this system gives no notice of a process's end that WatchExits reads.
func newExitKernel() (exitKernel, error) {
	return nil, fmt.Errorf("proc: WatchExits: no notice of a process's end is read on this system: %w", errors.ErrUnsupported)
}
