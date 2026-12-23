package proc

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
)

// disclaimMark is the argv[0] of the shim a Disclaim run, and on macOS a PriorityLow one, starts its
// program through, the caller's own binary, then the shim's mode (shimMode), the signals the caller
// ignores (ignoredWord), which the shim, a Go program, ignores again before its exec, the count of
// descriptors the program inherits, the count of the program's argv, and that argv, the program's
// path first. The program's environment is never in it, as any local user can read an argv by ps:
// the shim reads it from the descriptor after the program's (startAt). The shim starts with no
// environment of its own (disclaimShim).
const disclaimMark = "go-proc-disclaim-shim"

// The shim's modes, each a letter of its mode word: modeDisclaim sets the spawn's disclaim, and
// modeLow lowers the shim's nice (lowNice) before it. In each, the shim reports on the descriptor
// after its environment's, which the program does not inherit, that it is about to exec the program,
// or which step it could not take. The shim is the caller's file as it is at the run, so where that
// file was replaced since the caller started, the two are of different versions, and the mode word is
// all that tells the shim which form of report its caller reads. So a report whose form changes gets
// new words, never one an older version wrote: a shim starts nothing for a word it does not know.
const (
	modeDisclaim = "D"
	modeLow      = "L"
)

// shimMode is the shim's mode word for a run with disclaim and low, or "" for a run the shim does
// not start.
func shimMode(disclaim, low bool) string {
	mode := ""
	if disclaim {
		mode += modeDisclaim
	}
	if low {
		mode += modeLow
	}
	return mode
}

// disclaimSymbol is the private libSystem function a Disclaim run's shim sets its spawn's
// disclaim with.
const disclaimSymbol = "responsibility_spawnattrs_setdisclaim"

var (
	errNoDisclaim   = notHeld{fmt.Errorf("%w: Disclaim is macOS's alone, where a process has a responsible process, so a run with it starts nothing here: %w", ErrRefused, errors.ErrUnsupported)}
	errDisclaimGone = notHeld{fmt.Errorf("%w: Disclaim needs %s, private API this macOS does not give, so a run with it starts nothing: %w", ErrRefused, disclaimSymbol, errors.ErrUnsupported)}
	errDisclaimSelf = fmt.Errorf("%w: Disclaim starts the program through this process's own binary, whose path is unknown", ErrRefused)
)

// disclaimRefused is why c's Disclaim is not run here, or nil: on every system but macOS, and where
// the private function the shim calls is missing, by the seam's lookup where a test gives one.
func (c Cmd) disclaimRefused() error {
	if !c.Disclaim {
		return nil
	}
	lookup := symbol
	if c.seams().symbol != nil {
		lookup = c.seams().symbol
	}
	switch _, err := os.Executable(); {
	case !disclaimHere:
		return errNoDisclaim
	case lookup(disclaimSymbol) == 0:
		return errDisclaimGone
	case err != nil:
		return fmt.Errorf("%w: %w", errDisclaimSelf, err)
	}
	return nil
}

// disclaimed is the path and argv that start the program at path, with args, through the shim in
// mode, handing it files descriptors. Its environment goes on a descriptor (startAt).
func disclaimed(mode, path string, args []string, files int) (string, []string) {
	self, _ := os.Executable() //nolint:errcheck // disclaimRefused and priorityRefused refused a run without one
	head := []string{mode, ignoredWord(), strconv.Itoa(files), strconv.Itoa(1 + len(args)), path}
	return self, slices.Concat(head, args)
}
