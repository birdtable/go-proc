//go:build unix

package proc

import (
	"fmt"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: a helper sets its own nice by setpriority, which package os does not name
)

// lowPriority is the priority, as ownPriority reads it, a PriorityLow program of a caller at
// caller is given: its nice, lowered.
func lowPriority(caller int) int { return lowNice(caller) }

// ordinaryPriority is the system's ordinary priority, as ownPriority reads it, and resetRaises
// whether a PriorityReset start gives it to a tree of a caller below it: here a process may not
// lower its own nice. lowestPriority is the lowest there is, which any caller may set on itself.
const (
	ordinaryPriority = 0
	resetRaises      = false
	lowestPriority   = 19
)

// setOwnPriority sets this process's nice to nice: on Linux the calling thread's alone.
func setOwnPriority(nice int) error {
	if err := unix.Setpriority(unix.PRIO_PROCESS, 0, nice); err != nil {
		return fmt.Errorf("setpriority: %w", err)
	}
	return nil
}
