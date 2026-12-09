//go:build !darwin && !linux && !windows

package load

import (
	"errors"
	"fmt"
)

// read refuses: this package reads no load average on this system.
func read() ([3]float64, error) {
	return [3]float64{}, errors.New("this system keeps no load average that this package reads")
}

// online refuses: this package counts the CPUs online on Linux, macOS and Windows alone.
func online() (int, error) {
	return 0, fmt.Errorf("this system's CPUs online are not read: %w", errors.ErrUnsupported)
}
