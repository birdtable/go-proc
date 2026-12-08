//go:build !windows

package awake

import (
	"errors"
	"fmt"
)

// errNoWay is the refusal on a system with no way to hold. Windows always has one, its power request.
var errNoWay = fmt.Errorf("awake: this system has no sleep hold here: %w", errors.ErrUnsupported)
