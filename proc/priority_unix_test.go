//go:build unix

package proc

import "errors"

// lowPriority is the priority, as ownPriority reads it, a PriorityLow program of a caller at
// caller is given: its nice, lowered.
func lowPriority(caller int) int { return lowNice(caller) }

// setOwnPriority is refused: no row of these systems sets its own priority.
func setOwnPriority(int) error { return errors.ErrUnsupported }
