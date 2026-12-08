//go:build !windows

package proc

import (
	"errors"
	"fmt"
)

// errNoJoin is JoinTree on a system that does not keep a tree as one object a process joins: Windows
// alone does, as a Job Object.
var errNoJoin = fmt.Errorf("proc: a process joins a tree of its own on Windows alone, where the tree is a Job Object: %w", errors.ErrUnsupported)

// joinTree refuses: no tree here is one object to join.
func joinTree() (TreeID, error) { return "", errNoJoin }
