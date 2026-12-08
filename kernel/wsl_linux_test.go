package kernel

import "testing"

// TestWSLOnLinuxAsksTheRunningKernel: on Linux, WSL is whether the kernel Read gives is one
// Microsoft built, with no error, and asks no file.
//
// What it costs when this fails: WSL answers from something other than the running kernel, and a
// machine under WSL is taken for plain Linux.
func TestWSLOnLinuxAsksTheRunningKernel(t *testing.T) {
	t.Parallel()
	k, err := Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if in, err := WSL(); in != microsoft(k) || err != nil {
		t.Errorf("WSL: %v, %v, and the kernel %+v is WSL's: %v", in, err, k, microsoft(k))
	}
}
