//go:build !linux && !darwin && !windows

package proc

import (
	"errors"
	"os"
	"testing"
)

// TestSwitchesOfIsUnsupportedOffLinuxMacOSAndWindows: on every other system SwitchesOf gives a zero
// Switches and errNoSwitches, which wraps errors.ErrUnsupported.
//
// What it costs when this fails: a caller reads a system that counts nothing as a process that never
// woke.
func TestSwitchesOfIsUnsupportedOffLinuxMacOSAndWindows(t *testing.T) {
	t.Parallel()
	s, err := SwitchesOf(os.Getpid())
	if s != (Switches{}) || !errors.Is(err, errNoSwitches) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("SwitchesOf(this process) = %+v, %v, want a zero Switches and %v", s, err, errNoSwitches)
	}
}
