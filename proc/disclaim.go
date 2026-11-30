package proc

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
)

// disclaimMark is the argv[0] of the shim a Disclaim run starts its program through, the caller's
// own binary, then the count of descriptors the program inherits, the count of the program's argv,
// that argv, the program's path first, and the program's environment. The shim starts with no
// environment of its own (disclaimShim).
const disclaimMark = "go-proc-disclaim-shim"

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

// disclaimed is the path, argv and environment that start a Disclaim run's program at path, with
// args and env, through the shim, handing it files descriptors.
func disclaimed(path string, args, env []string, files int) (string, []string, []string) {
	self, _ := os.Executable() //nolint:errcheck // disclaimRefused refused a run without one
	head := []string{strconv.Itoa(files), strconv.Itoa(1 + len(args)), path}
	return self, slices.Concat(head, args, env), []string{}
}
