package proc

import (
	"errors"
	"maps"
	"slices"
	"testing"
)

// TestSelfAndChildrenIsUnsupportedWhereNoTableIsRead: on a system Table does not read,
// SelfAndChildren is an error that wraps errors.ErrUnsupported, and no map; where Table is read it is
// no error.
//
// What it costs when this fails: a caller on such a system reads an empty map as a process with no
// children, and takes a child that still runs for one that ended.
func TestSelfAndChildrenIsUnsupportedWhereNoTableIsRead(t *testing.T) {
	t.Parallel()
	procs, err := SelfAndChildren()
	if tableHere && (err != nil || len(procs) == 0) {
		t.Errorf("SelfAndChildren: %d processes, %v; want this process at least", len(procs), err)
	}
	if !tableHere && (!errors.Is(err, errors.ErrUnsupported) || procs != nil) {
		t.Errorf("SelfAndChildren where no table is read: %d processes, %v; want errors.ErrUnsupported and none", len(procs), err)
	}
}

// TestFamilyOfKeepsSelfAndItsChildrenAndIsAnErrorWithoutSelf: of a made table, familyOf keeps self and
// each process whose parent self is, and takes out self's parent, a grandchild and a process that is
// neither; of one without self it is an error and no map.
//
// What it costs when this fails: a caller that ends its own children ends a process that is not its
// child, or, where the system did not give its own row, reads a map without it as whole.
func TestFamilyOfKeepsSelfAndItsChildrenAndIsAnErrorWithoutSelf(t *testing.T) {
	t.Parallel()
	made := func() map[int]Proc {
		return map[int]Proc{
			10: {PID: 10, PPID: 1}, 20: {PID: 20, PPID: 10}, 30: {PID: 30, PPID: 20}, 31: {PID: 31, PPID: 20},
			40: {PID: 40, PPID: 30}, 50: {PID: 50, PPID: 10},
		}
	}
	got, err := familyOf(made(), 20)
	if pids := slices.Sorted(maps.Keys(got)); err != nil || !slices.Equal(pids, []int{20, 30, 31}) {
		t.Errorf("familyOf 20 = %v, %v; want 20, 30 and 31", pids, err)
	}
	if got, err := familyOf(made(), 60); err == nil || got != nil {
		t.Errorf("familyOf a pid not in the table = %v, %v; want an error and no map", got, err)
	}
}
