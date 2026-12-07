//go:build !darwin && !linux && !windows

package memory

import (
	"errors"
	"fmt"
)

// read refuses: this package reads memory on Linux, macOS and Windows alone.
func read() (Reading, error) {
	return Reading{}, fmt.Errorf("this system's memory is not read: %w", errors.ErrUnsupported)
}
