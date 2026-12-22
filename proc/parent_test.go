package proc

import (
	"errors"
	"testing"
)

// TestEndWithParentIsRefusedWhereNotHeld: a run with EndWithParent on a system that does not hold
// it, any but Linux, macOS and Windows, is refused with errNoParent, which wraps ErrRefused,
// ErrNotHeld and errors.ErrUnsupported; one without it, and one where it is held, is not. The row
// reads the refusal's own check, so it runs on every system, and Holds of a Cmd with EndWithParent
// says so where this system does not hold it, and only there, as Start of a Detached with it does.
//
// What it costs when this fails: a run asks that its tree end with its caller, on a system where no
// reaper has been proven, and its tree outlives a caller killed by SIGKILL, as if never asked.
func TestEndWithParentIsRefusedWhereNotHeld(t *testing.T) {
	t.Parallel()
	err := parentRefused(true, false)
	if !errors.Is(err, errNoParent) || !errors.Is(err, ErrRefused) || !errors.Is(err, ErrNotHeld) || !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("EndWithParent where not held: %v, want errNoParent, inside ErrRefused, ErrNotHeld and errors.ErrUnsupported", err)
	}
	for _, c := range []struct{ want, held bool }{{false, false}, {true, true}, {false, true}} {
		if err := parentRefused(c.want, c.held); err != nil {
			t.Errorf("EndWithParent %v where held is %v: %v, want no refusal", c.want, c.held, err)
		}
	}
	c := helperCmd(t, "touch", "unused")
	c.EndWithParent = true
	if _, err := Holds(c); errors.Is(err, errNoParent) == parentHeld {
		t.Errorf("Holds of a Cmd with EndWithParent, where held is %v: %v", parentHeld, err)
	}
	// With no Path, so where it is held the Start is refused for that, and nothing starts on any system.
	if _, err := Start(Detached{EndWithParent: true}); err == nil || errors.Is(err, errNoParent) == parentHeld {
		t.Errorf("Start of a Detached with EndWithParent and no Path, where held is %v: %v", parentHeld, err)
	}
}
