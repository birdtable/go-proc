//go:build !darwin && !windows

package screen

import (
	"errors"
	"fmt"
	"time"
)

// read answers nothing: this package reads the screen on macOS and Windows alone.
func read(time.Duration) Reading {
	err := fmt.Errorf("this system's screen is not read: %w", errors.ErrUnsupported)
	return Reading{LockedErr: err, InputErr: err}
}
