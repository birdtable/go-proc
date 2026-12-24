//go:build !darwin && !windows

package screen

import (
	"errors"
	"testing"
	"time"
)

// TestReadIsUnsupportedOffMacOSAndWindows: on every system but macOS and Windows, both answers are
// Unread, each with an error that matches errors.ErrUnsupported.
//
// What it costs when this fails: a caller on Linux is told "not locked" by a package that never
// looked, or cannot tell a system with no answer from one that failed to give it.
func TestReadIsUnsupportedOffMacOSAndWindows(t *testing.T) {
	t.Parallel()
	got := Read(time.Minute)
	check(t, "Read", got, Unread, Unread)
	if !errors.Is(got.LockedErr, errors.ErrUnsupported) || !errors.Is(got.InputErr, errors.ErrUnsupported) {
		t.Errorf("the reasons are %v and %v; want both to match errors.ErrUnsupported", got.LockedErr, got.InputErr)
	}
}
