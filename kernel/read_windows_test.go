package kernel

import (
	"regexp"
	"testing"
)

// TestReadOnWindowsIsTheRunningVersion: on Windows, Read's release is the running system's
// major.minor.build, as RtlGetVersion gives it whatever the program's manifest says, so 10 or more
// before the first dot, never the 6.2 a program with no manifest is told by GetVersionEx.
//
// What it costs when this fails: a caller on Windows 11 is told Windows 8, and turns off what the
// running system has.
func TestReadOnWindowsIsTheRunningVersion(t *testing.T) {
	t.Parallel()
	k, err := Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !regexp.MustCompile(`^(1[0-9]|[2-9][0-9])\.[0-9]+\.[0-9]+$`).MatchString(k.Release) {
		t.Errorf("Read's release on Windows is %q, want the running major.minor.build, 10 or more first", k.Release)
	}
}
