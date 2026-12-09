//go:build !unix && !windows

package kernel

import (
	"errors"
	"fmt"
)

// read refuses: this package reads the kernel on Unix and Windows alone.
func read() (Kernel, error) {
	return Kernel{}, fmt.Errorf("this system's kernel is not read: %w", errors.ErrUnsupported)
}
