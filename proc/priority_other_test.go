//go:build !unix && !windows

package proc

import "errors"

// ownPriority is 0: these systems run no program, so no priority is compared.
func ownPriority() (int, error) { return 0, nil }

// lowPriority is caller: these systems run no program, so no priority is compared.
func lowPriority(caller int) int { return caller }

// ordinaryPriority is the system's ordinary priority, as ownPriority reads it, and resetRaises
// whether a PriorityReset start gives it to a tree of a caller below it: these systems start none.
const (
	ordinaryPriority = 0
	resetRaises      = false
	lowestPriority   = 0
)

// setOwnPriority is refused: no row of these systems sets its own priority.
func setOwnPriority(int) error { return errors.ErrUnsupported }
