//go:build !unix && !windows

package proc

import (
	"errors"
	"fmt"
	"time"
)

// errNoOwnCPU is OwnCPU on a system that is neither Unix nor Windows, where go-proc has no call that
// reads a process's own CPU time.
var errNoOwnCPU = fmt.Errorf("proc: OwnCPU reads this process's own CPU time on Unix and Windows alone: %w", errors.ErrUnsupported)

// ownCPU refuses: no call reads this process's CPU time here.
func ownCPU() (time.Duration, error) { return 0, errNoOwnCPU }
