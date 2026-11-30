//go:build !darwin && !linux

package memory

import (
	"errors"
	"fmt"
)

// read refuses: this package reads memory on Linux and macOS alone.
func read() (Reading, error) {
	return Reading{}, fmt.Errorf("this system's memory is not read: %w", errors.ErrUnsupported)
}
