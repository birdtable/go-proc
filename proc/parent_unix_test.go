//go:build unix

package proc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestARunWhoseReaperCannotStartIsRefusedAndStartsNothing: a run with EndWithParent whose reaper
// cannot be started, a program that is not there, is refused with an error inside ErrRefused, Code
// -1, and its program never ran: the file the helper would make is not there.
//
// What it costs when this fails: a run asked to end with its caller starts with no reaper, and its
// tree outlives a caller killed by SIGKILL, as if never asked.
func TestARunWhoseReaperCannotStartIsRefusedAndStartsNothing(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "made")
	c := helperCmd(t, "touch", file)
	c.EndWithParent = true
	c.seam = &seams{reaper: []string{filepath.Join(t.TempDir(), "no-shell")}}
	res, err := Run(t.Context(), c)
	if !errors.Is(err, ErrRefused) || res.Code != -1 {
		t.Errorf("a run whose reaper cannot start: %v, Code %d, want ErrRefused and Code -1", err, res.Code)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the program ran: its file is there (%v), want it never started", err)
	}
}

// TestARunWithEndWithParentEndsAsWithoutIt: a run with EndWithParent, its reaper /bin/sh, of a
// program that writes and exits 0, ends so: no error, Code 0, End exited and its output whole. The
// reaper, told the leader ended by itself, kills nothing, and Run waits for it.
//
// What it costs when this fails: asking a run to end with its caller ends the run itself, or leaves
// a reaper behind for each run.
func TestARunWithEndWithParentEndsAsWithoutIt(t *testing.T) {
	t.Parallel()
	c := helperCmd(t, "write", "5", "0", "exit")
	c.EndWithParent = true
	res, err := Run(t.Context(), c)
	if err != nil || res.Code != 0 || res.End != EndExited || string(res.Stdout) != "ooooo" {
		t.Errorf("a run with EndWithParent: %v, Code %d, End %q, stdout %q, want Code 0, exited and ooooo", err, res.Code, res.End, res.Stdout)
	}
}
