//go:build unix && !linux && !darwin

package proc

import (
	"errors"
	"fmt"
	"syscall"
)

// programErrnos are the errnos of a start here that are the program's own (ErrNotStarted).
func programErrnos() []syscall.Errno { return unixErrnos() }

// programStep is true: a start here is one fork and exec, of the program itself.
func programStep(*process) bool { return true }

// leaderAsk is nil: Run cannot ask here whether its program's pid is still its own, so it does not, and
// sends by it unasked. Its sends would else all be refused, and it could end nothing.
func leaderAsk() func(pid int) (bool, error) { return nil }

// stillChild cannot ask here, so it refuses, and nothing is sent by the pid. Start and Foreground
// start nothing on these systems (errNoTreeID), so no leader of theirs is asked after.
func stillChild(pid int) (bool, error) {
	return false, fmt.Errorf("asking whether process %d is still this process's child: %w", pid, errors.ErrUnsupported)
}
