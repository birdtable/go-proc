//go:build !windows && !linux && !darwin

package proc

import (
	"errors"
	"fmt"
)

// errNoUsage is Usage and Pids on a system where they do not read a tree: Windows reads its Job
// Object, and Linux and macOS its process group from the process table.
var errNoUsage = fmt.Errorf("proc: a tree's usage and processes are read on Windows, Linux and macOS alone: %w", errors.ErrUnsupported)

// usageOf refuses: no tree here is read.
func usageOf(TreeID) (TreeUsage, error) { return TreeUsage{}, errNoUsage }

// pidsOf refuses: no tree here is read.
func pidsOf(TreeID) ([]int, error) { return nil, errNoUsage }

// given keeps nothing: Usage and Pids read no tree here.
func given(TreeID) {}
