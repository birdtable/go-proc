//go:build !linux

package proc

import (
	"errors"
	"os"
	"testing"
)

// TestThreadsOfIsUnsupportedOffLinux: on every system but Linux, ThreadsOf of this process gives no
// rows and errNoThreads, which wraps errors.ErrUnsupported.
//
// What it costs when this fails: a caller reads a system that gives no thread's switches as a
// process with no threads, or with none that wakes.
func TestThreadsOfIsUnsupportedOffLinux(t *testing.T) {
	t.Parallel()
	threads, err := ThreadsOf(os.Getpid())
	if threads != nil || !errors.Is(err, errNoThreads) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("ThreadsOf(this process) = %+v, %v, want no rows and %v", threads, err, errNoThreads)
	}
}
