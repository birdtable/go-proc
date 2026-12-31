//go:build !linux

package proc

import "testing"

// TestLeaveUnitByChangesNothingOutsideLinux: a tree with LeaveUnitBy, whether its value is absolute or
// not and with EndWithParent beside it, is started and stopped as one without it.
//
// What it costs when this fails: a caller that sets one value for all systems, as the field's doc says
// it may, is refused on macOS or Windows, which have no systemd unit to leave.
func TestLeaveUnitByChangesNothingOutsideLinux(t *testing.T) {
	t.Parallel()
	if treeIDHere == idNone {
		return // a tree cannot be named on this system, so Start starts none
	}
	for _, d := range []Detached{{LeaveUnitBy: "/usr/bin/systemd-run"}, {LeaveUnitBy: "systemd-run", EndWithParent: true}} {
		tree, r := detachedHelper(t, d, "hold")
		if err := Stop(tree.ID); err != nil {
			t.Errorf("Stop of a tree by %q: %v", d.LeaveUnitBy, err)
		}
		drained(t, "the tree, once stopped", r)
		_, _ = tree.Leader.Wait()
	}
}

// TestLeaveUnitChangesNothingOutsideLinux: a tree with LeaveUnit, alone or with LeaveUnitBy and
// EndWithParent beside it, is started and stopped as one without it.
//
// What it costs when this fails: a caller that asks on every system for a tree that leaves its unit is
// refused on macOS or Windows, which have none to leave.
func TestLeaveUnitChangesNothingOutsideLinux(t *testing.T) {
	t.Parallel()
	if treeIDHere == idNone {
		return // a tree cannot be named on this system, so Start starts none
	}
	for _, d := range []Detached{{LeaveUnit: true}, {LeaveUnit: true, LeaveUnitBy: "systemd-run", EndWithParent: true}} {
		tree, r := detachedHelper(t, d, "hold")
		if err := Stop(tree.ID); err != nil {
			t.Errorf("Stop of a tree with LeaveUnit, by %q: %v", d.LeaveUnitBy, err)
		}
		drained(t, "the tree, once stopped", r)
		_, _ = tree.Leader.Wait()
	}
}
