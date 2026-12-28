//go:build !unix

package proc

import (
	"errors"
	"fmt"
)

// errNoUmask is NarrowUmaskBy on a system with no umask.
var errNoUmask = fmt.Errorf("proc: this system has no umask, so no right is taken from what this process makes: %w", errors.ErrUnsupported)

// narrowUmask changes nothing: there is no umask here.
func narrowUmask(int) error { return errNoUmask }
