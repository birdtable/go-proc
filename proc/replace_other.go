//go:build !unix

package proc

import (
	"errors"
	"fmt"
)

// errNoReplace is Replace on a system with no exec that keeps the process.
var errNoReplace = notHeld{fmt.Errorf("%w: this system has no call that makes a process another program, and Replace starts no child in its place: %w", ErrRefused, errors.ErrUnsupported)}

// replace refuses: there is no exec here.
func replace(string, []string, []string) error { return errNoReplace }
