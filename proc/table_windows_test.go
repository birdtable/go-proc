package proc

import (
	"maps"
	"slices"
	"testing"
	"time"
)

// TestWithoutStrangersKeepsAProcessOnlyWhereItsOwnHandleNamesThisOneAsItsParent: of a made table whose
// processes all name self's pid as their parent's, withoutStrangers keeps self, whose own parent is not
// asked for, and the one whose handle names self, and takes out one whose handle names another parent
// and one whose parent was not read.
//
// What it costs when this fails: a caller that ends its own children by SelfAndChildren ends a process
// of somebody else's, which Windows gave the pid of a child that had just ended.
func TestWithoutStrangersKeepsAProcessOnlyWhereItsOwnHandleNamesThisOneAsItsParent(t *testing.T) {
	t.Parallel()
	made := map[int]Proc{
		8:  {PID: 8, PPID: 4},
		12: {PID: 12, PPID: 8},
		16: {PID: 16, PPID: 8},
		20: {PID: 20, PPID: 8},
		24: {PID: 24, PPID: 8},
	}
	got := withoutStrangers(made, map[int]uintptr{12: 8, 16: 4, 20: 0}, 8)
	if pids := slices.Sorted(maps.Keys(got)); !slices.Equal(pids, []int{8, 12}) {
		t.Errorf("withoutStrangers of self 8 = %v; want 8 and 12, whose handle alone names 8", pids)
	}
}

// TestWithoutOlderLeavesOutAProcessThatStartedBeforeThisOneOrWhoseStartIsNotRead: of a made table
// whose processes all name self's pid as their parent's, withoutOlder keeps self and those that started
// with it or after it, and takes out one that started before it and one whose start was not read. With
// self's own start not read, or no self, it is an error and no map.
//
// What it costs when this fails: a caller that ends its own children by SelfAndChildren ends the child
// of a process that ended and whose pid Windows gave to the caller.
func TestWithoutOlderLeavesOutAProcessThatStartedBeforeThisOneOrWhoseStartIsNotRead(t *testing.T) {
	t.Parallel()
	at := func(n uint64) Born { return Born{count: n, unit: 100 * time.Nanosecond} }
	made := func(self Born) map[int]Proc {
		return map[int]Proc{
			8:  {PID: 8, PPID: 4, Born: self},
			12: {PID: 12, PPID: 8, Born: at(99)},
			16: {PID: 16, PPID: 8, Born: at(100)},
			20: {PID: 20, PPID: 8, Born: at(101)},
			24: {PID: 24, PPID: 8},
		}
	}
	got, err := withoutOlder(made(at(100)), 8)
	if pids := slices.Sorted(maps.Keys(got)); err != nil || !slices.Equal(pids, []int{8, 16, 20}) {
		t.Errorf("withoutOlder of self 8 = %v, %v; want 8, 16 and 20", pids, err)
	}
	if got, err := withoutOlder(made(Born{}), 8); err == nil || got != nil {
		t.Errorf("withoutOlder with self's start not read = %v, %v; want an error and no map", got, err)
	}
	if got, err := withoutOlder(made(at(100)), 28); err == nil || got != nil {
		t.Errorf("withoutOlder of a self not in the table = %v, %v; want an error and no map", got, err)
	}
}
