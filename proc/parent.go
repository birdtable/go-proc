package proc

import (
	"errors"
	"fmt"
)

// errNoParent is a run or a detached tree with EndWithParent on a system that does not hold it: one other than Linux,
// macOS and Windows, built at init. Nothing is started.
var errNoParent = notHeld{fmt.Errorf("%w: EndWithParent is held on Linux, macOS and Windows alone, so nothing was started: %w", errRefused, errors.ErrUnsupported)}

// parentRefused is why a run or a Start that asks EndWithParent, want, is refused where held says whether the
// system holds it (parentHeld), or nil.
func parentRefused(want, held bool) error {
	if want && !held {
		return errNoParent
	}
	return nil
}
