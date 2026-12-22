//go:build !windows

package load

import (
	"errors"
	"testing"
	"time"
)

// TestBusyIsRefusedAsUnsupportedOffWindows: on every system but Windows, Busy gives the zero
// BusyReading and an error that matches errors.ErrUnsupported, for a window it would read on Windows
// and for one it would refuse there.
//
// What it costs when this fails: a caller reads 0 CPUs busy where nothing was read, and takes the
// machine for idle.
func TestBusyIsRefusedAsUnsupportedOffWindows(t *testing.T) {
	t.Parallel()
	for _, window := range []time.Duration{minWindow, 0} {
		if r, err := Busy(t.Context(), window); !errors.Is(err, errors.ErrUnsupported) || r != (BusyReading{}) {
			t.Errorf("Busy(%v) = %+v, %v; want the zero BusyReading and an error that matches errors.ErrUnsupported", window, r, err)
		}
	}
}
