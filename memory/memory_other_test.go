//go:build !darwin && !linux && !windows

package memory

import (
	"errors"
	"reflect"
	"testing"
)

// TestReadRefusesWithErrUnsupported: on every system but macOS, Linux and Windows, Read returns
// a zero Reading and an error that matches errors.ErrUnsupported.
//
// What it costs when this fails: a caller on such a system reads a machine with no memory, or one made
// up, where no figure was read at all.
func TestReadRefusesWithErrUnsupported(t *testing.T) {
	t.Parallel()
	r, err := Read()
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("Read() error = %v; want one that matches errors.ErrUnsupported", err)
	}
	if !reflect.DeepEqual(r, Reading{}) {
		t.Fatalf("Read() = %+v with its error; want the zero Reading", r)
	}
}
