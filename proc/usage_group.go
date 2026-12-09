//go:build linux || darwin

package proc

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"syscall" //nolint:depguard // arch.ports.23: kill(-pgid, 0) and the ESRCH it answers for a group with no process, which package os does not name
	"time"
)

// treeReads is what Usage and Pids keep of each tree id Start and Foreground gave in this process: the
// last CPU read of each live member, by its pid and start time, so a pid another process took later is
// a new member, the sum of the last reads of the members that ended, and whether the tree was found
// gone. An id not in it is not one this process gave.
var treeReads = struct { //nolint:gochecknoglobals // the ids this process gave and their reads, kept for the process's life
	sync.Mutex
	trees map[TreeID]*keptTree
}{trees: map[TreeID]*keptTree{}}

// keptTree is one id's reads: each live member's last CPU read, by (pid, start); ended, the sum of
// the last reads of the members a read no longer found in the group, each folded in and its entry
// dropped at that read, so cpu holds the members the last read found and no more; and gone once a
// read found no process in the group, by the listing and the probe both, or the leader's pid named a
// later process.
type keptTree struct {
	cpu   map[memberKey]time.Duration
	ended time.Duration
	gone  bool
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

// usageOf is Usage here: the tree read by membersOf from Table, with kill(-pgid, 0) as its probe.
func usageOf(id TreeID) (TreeUsage, error) {
	return usageWith(id, Table, groupLives)
}

// pidsOf is Pids here: the live members membersOf reads, by pid.
func pidsOf(id TreeID) ([]int, error) {
	var pids []int
	err := membersOf(id, Table, groupLives, func(_ *keptTree, live []int, _ int) { pids = live })
	return pids, err
}

// usageWith is Usage of id read from list, with lives as the probe membersOf asks once list shows
// no member: its CPU the sum of each member's last read, those that ended included, and its live
// members those list shows, Unread of them refused.
func usageWith(id TreeID, list func() (map[int]Proc, error), lives func(pgid int) bool) (TreeUsage, error) {
	var u TreeUsage
	err := membersOf(id, list, lives, func(t *keptTree, live []int, unread int) {
		u.CPU = t.ended
		for _, d := range t.cpu {
			u.CPU += d
		}
		u.Live, u.Unread = len(live), unread
	})
	return u, err
}

// groupLives is whether a process is in group pgid, as kill(-pgid, 0) answers: no only at ESRCH, so
// a group of another user's processes, EPERM, lives though the listing may not show them, as does
// one of exits not yet reaped, which macOS answers EPERM for. It goes by signalPid, and sends nothing.
func groupLives(pgid int) bool {
	return !errors.Is(signalPid(syscall.Kill, -pgid, 0), syscall.ESRCH)
}

// membersOf reads the tree id names, an id Start or Foreground gave in this process (errTreeID
// otherwise), from one listing, list: its members are the processes of the leader's process group,
// the set Stop signals. Each member's CPU read is kept by its pid and start time, and a kept member
// list no longer shows in the group, by that pid and start time, has its last read folded into the
// tree's ended sum and its entry dropped, so a tree whose members come and go keeps its live members
// and one sum. A process that left the group by setpgid is one member ended; should it rejoin, it is
// read again from its whole CPU, so what it used before it left counts twice. Then got is handed
// the kept reads, the live members' pids, in order, and how many of them list gave no CPU read of.
// The tree is gone, ErrStale, once list shows no process in the group and lives also says none is,
// or once the leader's pid names a process started later than the leader, which leads a group of
// the same number that is not the tree's; it stays gone. A group lives answers for, though list
// shows none of it, is live and unread: got is handed no member. While a member lives, the leader's exit
// is one member ended. A member that ended and is not yet reaped is listed by the system, so it is
// live here until reaped, as the leader Stop ended is until Leader.Wait. A group that took the
// number after every member was gone, and whose own leader also ended before the next read, is not
// told apart from the tree: no start time of it is left to read.
func membersOf(id TreeID, list func() (map[int]Proc, error), lives func(pgid int) bool, got func(t *keptTree, live []int, unread int)) error {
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
	procs, err := list()
	if err != nil {
		return fmt.Errorf("proc: reading tree %s: %w", id, err)
	}
	if p, in := procs[pid]; in && p.Born.count != born {
		t.gone, t.cpu = true, nil
		return errStale
	}
	var live []int
	unread := 0
	listed := make(map[memberKey]bool, len(t.cpu))
	for _, p := range procs {
		if p.Group != pid {
			continue
		}
		live = append(live, p.PID)
		key := memberKey{pid: p.PID, born: p.Born.count}
		listed[key] = true
		if !p.CPURead {
			unread++
			continue
		}
		t.cpu[key] = p.CPU
	}
	for key, d := range t.cpu {
		if !listed[key] {
			t.ended += d
			delete(t.cpu, key)
		}
	}
	if len(live) == 0 && !lives(pid) {
		t.gone, t.cpu = true, nil
		return errStale
	}
	slices.Sort(live)
	got(t, live, unread)
	return nil
}
