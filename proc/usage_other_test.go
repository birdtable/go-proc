//go:build !windows

package proc

import (
	"errors"
	"testing"
)

// TestJoinTreeIsUnsupportedOffWindows: on every system but Windows, JoinTree gives no id and
// errNoJoin, which wraps errors.ErrUnsupported.
//
// What it costs when this fails: JoinTree says a process joined a tree that Stop then cannot end.
func TestJoinTreeIsUnsupportedOffWindows(t *testing.T) {
	t.Parallel()
	if id, err := JoinTree(); !errors.Is(err, errNoJoin) || !errors.Is(err, errors.ErrUnsupported) || id != "" {
		t.Errorf("JoinTree() = %q, %v, want nothing and %v", id, err, errNoJoin)
	}
}
