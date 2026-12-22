//go:build unix

package proc

import "errors"

// lowPriority is the priority, as ownPriority reads it, a PriorityLow program of a caller at
// caller is given: its nice, lowered.
func lowPriority(caller int) int { return lowNice(caller) }

// ordinaryPriority is the system's ordinary priority, as ownPriority reads it, and resetRaises
// whether a PriorityReset start gives it to a tree of a caller below it: here a process may not
// lower its own nice.
const (
	ordinaryPriority = 0
	resetRaises      = false
)

// setOwnPriority is refused: no row of these systems sets its own priority.
func setOwnPriority(int) error { return errors.ErrUnsupported }
