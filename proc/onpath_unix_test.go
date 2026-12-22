//go:build linux || darwin

package proc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall" //nolint:depguard // arch.ports.23: the row makes its FIFO by mkfifo, which os does not give
	"testing"
)

// TestOnUnixOnPathGivesAFileThisUserMayExecuteAndStartsNone: a #! file this user may execute is a
// Program and never a Script; one with no execute bit is neither, and one whose bit is for others
// alone is a Program only to root, whom the system lets execute it. A FIFO with the bit is no
// Program. A folder this user can't search is passed over. No planted file, each of which would write
// a mark, was started.
//
// What it costs when this fails: a caller is told a tool is there that the system refuses to start, or
// a look runs the tool.
func TestOnUnixOnPathGivesAFileThisUserMayExecuteAndStartsNone(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	mark := filepath.Join(tmp, "mark")
	script := "#!/bin/sh\n: > '" + mark + "'\n"
	mine := plant(t, filepath.Join(tmp, "mine"), "tool", script, 0o700)
	unset := plant(t, filepath.Join(tmp, "unset"), "tool", script, 0o600)
	others := plant(t, filepath.Join(tmp, "others"), "tool", script, 0o605)
	closed := filepath.Join(tmp, "closed")
	if err := os.Mkdir(closed, 0); err != nil {
		t.Fatal(err)
	}
	piped := filepath.Join(tmp, "piped")
	if err := os.Mkdir(piped, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(piped, "tool"), 0o700); err != nil {
		t.Fatal(err)
	}

	wantHit(t, "a #! file with the bit", "tool", filepath.Dir(mine), PathHit{Program: mine})
	wantHit(t, "a #! file without it", "tool", filepath.Dir(unset), PathHit{})
	wantHit(t, "one without it before one with it", "tool", pathOf(filepath.Dir(unset), filepath.Dir(mine)), PathHit{Program: mine})
	wantHit(t, "a folder with no access first", "tool", pathOf(closed, filepath.Dir(mine)), PathHit{Program: mine})
	wantHit(t, "a FIFO with the bit", "tool", piped, PathHit{})
	want := PathHit{}
	if Elevated() {
		want.Program = others
	}
	wantHit(t, "a bit for others alone", "tool", filepath.Dir(others), want)
	if _, err := os.Stat(mark); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the mark a planted program writes when it is started: %v, want it not there", err)
	}
}
