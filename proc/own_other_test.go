//go:build !unix && !windows

package proc

import (
	"errors"
	"testing"
)

// TestOwnCPUIsUnsupportedOffUnixAndWindows: on every system that is neither Unix nor Windows, OwnCPU
// gives 0 and errNoOwnCPU, which wraps errors.ErrUnsupported.
//
// What it costs when this fails: a caller reads no CPU time as a process that used none.
func TestOwnCPUIsUnsupportedOffUnixAndWindows(t *testing.T) {
	t.Parallel()
	d, err := OwnCPU()
	if d != 0 || !errors.Is(err, errNoOwnCPU) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("OwnCPU() = %v, %v, want 0 and %v", d, err, errNoOwnCPU)
	}
}
