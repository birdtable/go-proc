//go:build !darwin && !linux

package load

import (
	"errors"
	"fmt"
)

// read refuses: Windows keeps no load average, and this package reads none on any other system.
func read() ([3]float64, error) {
	return [3]float64{}, errors.New("this system keeps no load average that this package reads")
}

// online refuses: this package counts the CPUs online on Linux and macOS alone.
func online() (int, error) {
	return 0, fmt.Errorf("this system's CPUs online are not read: %w", errors.ErrUnsupported)
}
