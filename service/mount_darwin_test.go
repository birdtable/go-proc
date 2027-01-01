package service

import (
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
)

// TestTheKindOfAMountIsReadOnMacOS: on macOS the kind of the file system / is on is apfs and the one
// /dev is on devfs, and a path that is not there is fs.ErrNotExist.
//
// What it costs when this fails: Move cannot tell a place macOS runs a translocated app from, and moves
// a service to a program that is gone once the app ends.
func TestTheKindOfAMountIsReadOnMacOS(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{"/": "apfs", "/dev": "devfs"} {
		if kind, err := mountKind(path); err != nil || kind != want {
			t.Errorf("mountKind(%s) is %q, %v; want %s", path, kind, err, want)
		}
	}
	if kind, err := mountKind(filepath.Join(t.TempDir(), "none")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("mountKind of a path that is not there is %q, %v; want fs.ErrNotExist", kind, err)
	}
}
