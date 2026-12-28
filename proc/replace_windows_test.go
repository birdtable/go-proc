package proc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestReplaceAndNarrowUmaskByAreRefusedOnWindows: on Windows Replace by a program that would make a file
// returns an error that matches ErrRefused, ErrNotHeld and errors.ErrUnsupported, and the file is not
// made; and NarrowUmaskBy(0o077) returns one that matches errors.ErrUnsupported.
//
// What it costs when this fails: a caller goes on as if its files were its user's alone, or as if its
// program had taken its place, on the one system where neither can be.
func TestReplaceAndNarrowUmaskByAreRefusedOnWindows(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(t.TempDir(), "mark")
	if err := Replace(exe, []string{helperMode + "touch", mark}, Bare("GORACE")); !errors.Is(err, ErrRefused) || !errors.Is(err, ErrNotHeld) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Replace: %v, want ErrRefused, ErrNotHeld and errors.ErrUnsupported", err)
	}
	if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Replace ran the program (%v), want nothing started", err)
	}
	if err := NarrowUmaskBy(0o077); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("NarrowUmaskBy: %v, want errors.ErrUnsupported", err)
	}
}
