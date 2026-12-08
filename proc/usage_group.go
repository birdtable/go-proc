//go:build linux || darwin

package proc

import (
	"fmt"
	"slices"
	"sync"
	"time"
)

// treeReads is what Usage and Pids keep of each tree id Start and Foreground gave in this process: the
// last CPU read of each member, by its pid and start time, so a pid another process took later is a
// new member, and whether the tree was found gone. An id not in it is not one this process gave.
var treeReads = struct { //nolint:gochecknoglobals // the ids this process gave and their reads, kept for the process's life
	sync.Mutex
	trees map[TreeID]*keptTree
}{trees: map[TreeID]*keptTree{}}

// keptTree is one id's reads: each member's last CPU read, by (pid, start), and gone once no member
// was alive at a read, or the leader's pid named a later process.
type keptTree struct {
	cpu  map[memberKey]time.Duration
	gone bool
}

// memberKey is a member of a tree: its pid and its start time as Table reads it.
type memberKey struct {
	pid  int
	born uint64
}

// given keeps id, which Start or Foreground has just given, for Usage and Pids.
func given(id TreeID) {
	treeReads.Lock()
	defer treeReads.Unlock()
	treeReads.trees[id] = &keptTree{cpu: map[memberKey]time.Duration{}}
}

// usageOf is Usage here: the tree read by membersOf, its CPU the sum of each member's last read,
// those that ended included.
func usageOf(id TreeID) (TreeUsage, error) {
	var u TreeUsage
	err := membersOf(id, func(t *keptTree, live []int) {
		for _, d := range t.cpu {
			u.CPU += d
		}
		u.Live = len(live)
	})
	return u, err
}

// pidsOf is Pids here: the live members membersOf reads, by pid.
func pidsOf(id TreeID) ([]int, error) {
	var pids []int
	err := membersOf(id, func(_ *keptTree, live []int) { pids = live })
	return pids, err
}

// membersOf reads the tree id names, an id Start or Foreground gave in this process (errTreeID
// otherwise), from one Table: its members are the processes of the leader's process group, the set
// Stop signals. Each member's CPU read is kept by its pid and start time, then got is handed the
// kept reads and the live members' pids, in order. The tree is gone, ErrStale, once no process is in
// the group, or once the leader's pid names a process started later than the leader, which leads a
// group of the same number that is not the tree's; it stays gone. While a member lives, the leader's
// exit is one member ended. A member that ended and is not yet reaped is listed by the system, so it
// is live here until reaped, as the leader Stop ended is until Leader.Wait. A group that took the
// number after every member was gone, and whose own leader also ended before the next read, is not
// told apart from the tree: no start time of it is left to read.
func membersOf(id TreeID, got func(t *keptTree, live []int)) error {
	pid, born, _, ok := parseTreeID(id)
	treeReads.Lock()
	defer treeReads.Unlock()
	t := treeReads.trees[id]
	switch {
	case !ok || t == nil:
		return fmt.Errorf("proc: reading tree %s, which Start and Foreground did not give in this process: %w", id, errTreeID)
	case t.gone:
		return errStale
	}
	procs, err := Table()
	if err != nil {
		return fmt.Errorf("proc: reading tree %s: %w", id, err)
	}
	if p, in := procs[pid]; in && p.Born.count != born {
		t.gone, t.cpu = true, nil
		return errStale
	}
	var live []int
	for _, p := range procs {
		if p.Group != pid {
			continue
		}
		live = append(live, p.PID)
		if p.CPURead {
			t.cpu[memberKey{pid: p.PID, born: p.Born.count}] = p.CPU
		}
	}
	if len(live) == 0 {
		t.gone, t.cpu = true, nil
		return errStale
	}
	slices.Sort(live)
	got(t, live)
	return nil
}
