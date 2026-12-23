//go:build windows

package proc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the row reads a file's access list, which package os does not give
)

// umaskMode runs the umask-around mode, and says whether mode and args are it: it makes the file
// before, calls NarrowUmask, makes the file after, and exits 0.
func umaskMode(mode string, args []string) (int, bool) {
	if mode != "umask-around" || len(args) != 2 {
		return 0, false
	}
	before := os.WriteFile(args[0], nil, 0o666)
	NarrowUmask()
	return wrote(0, errors.Join(before, os.WriteFile(args[1], nil, 0o666))), true
}

// accessOf is the access list of file, as text.
func accessOf(t *testing.T, file string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(file, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("reading the access list of %s: %v", file, err)
	}
	return sd.String()
}

// TestNarrowUmaskChangesNothingOnWindows: on Windows NarrowUmask returns, and a file the process makes
// after it has the access list of one it made before, in the same folder.
//
// What it costs when this fails: a caller that runs on every system changes who may open its files on
// the one where the doc says nothing is done.
func TestNarrowUmaskChangesNothingOnWindows(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	before, after := filepath.Join(dir, "before"), filepath.Join(dir, "after")
	res, err := Run(t.Context(), helperCmd(t, "umask-around", before, after))
	if err != nil || res.Code != 0 {
		t.Fatalf("umask-around: %v, Code %d, stderr %q", err, res.Code, res.Stderr)
	}
	if was, is := accessOf(t, before), accessOf(t, after); was == "" || was != is {
		t.Errorf("the access list of a file made after NarrowUmask is %q, and of one made before it %q", is, was)
	}
}
