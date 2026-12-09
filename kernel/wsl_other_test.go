//go:build !linux

package kernel

import "testing"

// TestWSLIsFalseOffLinux: on macOS and Windows, WSL is false with no error, whatever the kernel's
// name: a process there runs under no Linux kernel, and a Windows process is not under WSL.
//
// What it costs when this fails: a caller on Windows or macOS takes itself for WSL and looks for
// /mnt/c, or stops on an error where the answer is plainly no.
func TestWSLIsFalseOffLinux(t *testing.T) {
	t.Parallel()
	if in, err := WSL(); in || err != nil {
		t.Errorf("WSL: %v, %v, want false and no error", in, err)
	}
}
