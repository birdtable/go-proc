//go:build !darwin && !linux && !windows

package load

import (
	"errors"
	"testing"
)

// TestReadRefusesWithErrNoAverage: on every system but macOS, Linux and Windows, Read returns a
// zero Reading and an error that matches ErrNoAverage and errors.ErrUnsupported.
//
// What it costs when this fails: a caller on such a system reads a load of zero, or one made up, and
// takes the machine for idle when no figure was read at all.
func TestReadRefusesWithErrNoAverage(t *testing.T) {
	t.Parallel()
	r, err := Read()
	if !errors.Is(err, ErrNoAverage) || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("Read() error = %v; want one that matches ErrNoAverage and errors.ErrUnsupported", err)
	}
	if r != (Reading{}) {
		t.Fatalf("Read() = %+v with its error; want the zero Reading", r)
	}
}

// TestOnlineRefusesWithErrUnsupported: on every system but macOS, Linux and Windows, Online
// returns 0 and an error that matches errors.ErrUnsupported.
//
// What it costs when this fails: a caller on such a system divides by a count of CPUs made up.
func TestOnlineRefusesWithErrUnsupported(t *testing.T) {
	t.Parallel()
	if n, err := Online(); !errors.Is(err, errors.ErrUnsupported) || n != 0 {
		t.Fatalf("Online() = %d, %v; want 0 and an error that matches errors.ErrUnsupported", n, err)
	}
}
