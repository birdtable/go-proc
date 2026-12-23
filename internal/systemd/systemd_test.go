package systemd

import (
	"os"
	"path/filepath"
	"testing"
)

// TestAFolderThatCouldNotBeLookedAtIsAnErrorAndNeverANo: the look IsInit makes at its folder is true
// for a folder, false with no error where nothing is or where a file is, and the look's error, not a
// plain false, for a path that can't be looked at, here one that holds a NUL.
//
// What it costs when this fails: a caller is told that systemd is not this system's init when nobody
// could look.
func TestAFolderThatCouldNotBeLookedAtIsAnErrorAndNeverANo(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		what, path string
		is         bool
	}{
		{"a folder", dir, true},
		{"nothing", filepath.Join(dir, "none"), false},
		{"a file", file, false},
	} {
		if is, err := isFolder(r.path); is != r.is || err != nil {
			t.Errorf("%s: %t, %v; want %t and no error", r.what, is, err, r.is)
		}
	}
	if is, err := isFolder(filepath.Join(dir, "a\x00b")); is || err == nil {
		t.Errorf("a path that can't be looked at: %t, %v; want false and the look's error", is, err)
	}
}
