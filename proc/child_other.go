//go:build unix && !linux && !darwin

package proc

import (
	"errors"
	"fmt"
)

// stillChild cannot ask here, so it refuses, and nothing is sent by the pid. Start and Foreground
// start nothing on these systems (errNoTreeID), so no leader of theirs is asked after.
func stillChild(pid int) (bool, error) {
	return false, fmt.Errorf("asking whether process %d is still this process's child: %w", pid, errors.ErrUnsupported)
}
