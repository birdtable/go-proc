//go:build linux || darwin

package proc

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// reads is how many times a test of Usage reads a tree for a change it waits on, a busy child's
// CPU or a child's exit, before it fails: each read is one Table, some milliseconds, so a few
// seconds in all.
const reads = 3000

// startShTree starts /bin/sh -c script as a tree, and once the test ends kills what is left of the
// tree's group, its leader gone or not, and reaps the leader unless reaped is set.
func startShTree(t *testing.T, script string, reaped *bool) Tree {
	t.Helper()
	tree, err := Start(Detached{Path: "/bin/sh", Args: []string{"-c", script}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		endGroup(tree.Leader.Pid())
		if reaped == nil || !*reaped {
			_, _ = tree.Leader.Wait() // a leader killed above is only reaped here
		}
	})
	return tree
}

// usageUntil reads Usage of id until ok holds for it, up to reads times, and gives the last read.
func usageUntil(t *testing.T, id TreeID, ok func(TreeUsage) bool) (TreeUsage, bool) {
	t.Helper()
	var u TreeUsage
	for range reads {
		var err error
		if u, err = Usage(id); err != nil {
			t.Fatalf("Usage: %v", err)
		}
		if ok(u) {
			return u, true
		}
	}
	return u, false
}

// TestUsageOfABusyTreeGrows: on Linux and macOS, Usage of a tree whose child spins reads a CPU time
// above zero, and a later read reads more.
//
// What it costs when this fails: a caller watching a tree for work reads a busy tree as idle, and
// stops or flags a tree that is running.
func TestUsageOfABusyTreeGrows(t *testing.T) {
	t.Parallel()
	tree := startShTree(t, "while :; do :; done & wait", nil)
	first, ok := usageUntil(t, tree.ID, func(u TreeUsage) bool { return u.CPU > 0 })
	if !ok {
		t.Fatalf("Usage of a busy tree = %+v after %d reads, want a CPU time above zero", first, reads)
	}
	if later, ok := usageUntil(t, tree.ID, func(u TreeUsage) bool { return u.CPU > first.CPU }); !ok {
		t.Errorf("Usage of a busy tree = %+v after %d reads, want more CPU than the first read's %v", later, reads, first.CPU)
	}
}

// TestUsageOfATreeKeepsTheCPUOfAChildThatEnded: on Linux and macOS, once a tree's busy child has
// exited, Usage reads no less CPU than it read while the child ran, and one live process.
//
// What it costs when this fails: a tree's CPU time falls when a process of it ends, so a caller
// that reads the growth between two reads reads a negative or a zero for a tree that worked.
func TestUsageOfATreeKeepsTheCPUOfAChildThatEnded(t *testing.T) {
	t.Parallel()
	tree := startShTree(t, "(i=0; while [ $i -lt 400000 ]; do i=$((i+1)); done) & wait; exec sleep 600", nil)
	running, ok := usageUntil(t, tree.ID, func(u TreeUsage) bool { return u.Live == 2 && u.CPU > 0 })
	if !ok {
		t.Fatalf("Usage of a tree with a busy child = %+v after %d reads, want 2 live and a CPU time above zero", running, reads)
	}
	ended, ok := usageUntil(t, tree.ID, func(u TreeUsage) bool { return u.Live == 1 })
	if !ok {
		t.Fatalf("Usage of a tree whose child ends = %+v after %d reads, want 1 live", ended, reads)
	}
	if ended.CPU < running.CPU {
		t.Errorf("Usage once the child ended = %+v, want no less CPU than the %v read while it ran", ended, running.CPU)
	}
}

// TestPidsListsTheTreesLiveProcesses: on Linux and macOS, Pids of a tree whose leader runs two
// children lists the leader and those two, the processes of the leader's group, in order.
//
// What it costs when this fails: a caller ends, waits for or watches processes of the tree by the
// pids Pids gives, and misses one of the tree or acts on another program's.
func TestPidsListsTheTreesLiveProcesses(t *testing.T) {
	t.Parallel()
	tree := startShTree(t, "sleep 600 & sleep 600 & wait", nil)
	if _, ok := usageUntil(t, tree.ID, func(u TreeUsage) bool { return u.Live == 3 }); !ok {
		t.Fatalf("the tree never held 3 processes in %d reads", reads)
	}
	pids, err := Pids(tree.ID)
	if err != nil {
		t.Fatalf("Pids: %v", err)
	}
	procs, err := Table()
	if err != nil {
		t.Fatal(err)
	}
	var want []int
	for pid, p := range procs {
		if p.Group == tree.Leader.Pid() {
			want = append(want, pid)
		}
	}
	slices.Sort(want)
	if !slices.Equal(pids, want) || len(pids) != 3 || !slices.Contains(pids, tree.Leader.Pid()) {
		t.Errorf("Pids = %v, want the leader %d and its two children, the group's %v", pids, tree.Leader.Pid(), want)
	}
}

// TestUsageOfATreeWhoseLeaderExitedReadsTheChildLeft: on Linux and macOS, once a tree's leader has
// exited and been reaped while its child runs on in the group, Usage and Pids still answer, with
// that child alone live.
//
// What it costs when this fails: a tree whose leader exited while a hung child holds its slot reads
// as gone, so the caller stops watching the one process still running.
func TestUsageOfATreeWhoseLeaderExitedReadsTheChildLeft(t *testing.T) {
	t.Parallel()
	reaped := false
	tree := startShTree(t, "sleep 600 &", &reaped)
	if state, err := tree.Leader.Wait(); err != nil || !state.Success() {
		t.Fatalf("the leader: %v, %v, want it to exit 0", state, err)
	}
	reaped = true
	u, err := Usage(tree.ID)
	if err != nil || u.Live != 1 {
		t.Fatalf("Usage of a tree whose leader exited = %+v, %v, want 1 live", u, err)
	}
	pids, err := Pids(tree.ID)
	if err != nil || len(pids) != 1 || pids[0] == tree.Leader.Pid() {
		t.Fatalf("Pids of a tree whose leader exited = %v, %v, want its child alone", pids, err)
	}
	if p, err := Table(); err != nil || p[pids[0]].Group != tree.Leader.Pid() {
		t.Errorf("Pids' %d is in group %d (%v), want the tree's, %d", pids[0], p[pids[0]].Group, err, tree.Leader.Pid())
	}
}

// TestUsageRefusesAnIDThisProcessDidNotGive: on Linux and macOS, Usage and Pids of an id not in
// Start's form, or in it but not given by Start or Foreground in this process (a live tree's own
// pid with another start time, or with another place), are errTreeID and nothing; once a tree this
// process started has no process left, Stop having ended it and its leader reaped, both are
// ErrStale.
//
// What it costs when this fails: a caller reads a tree it did not start, or another program's group
// that took a gone tree's number, as its own, and acts on what it reads.
func TestUsageRefusesAnIDThisProcessDidNotGive(t *testing.T) {
	t.Parallel()
	reaped := false
	tree := startShTree(t, "exec sleep 600", &reaped)
	pid, born, _, ok := parseTreeID(tree.ID)
	if !ok {
		t.Fatalf("Start gave %q, which parseTreeID does not read", tree.ID)
	}
	other := TreeID(strconv.Itoa(pid) + "." + strconv.FormatUint(born+1, 10))
	for _, id := range []TreeID{"", "x", "4242", other, tree.ID + ".0", other + ".0"} {
		if u, err := Usage(id); !errors.Is(err, errTreeID) || u != (TreeUsage{}) {
			t.Errorf("Usage(%q) = %+v, %v, want nothing and errTreeID", id, u, err)
		}
		if pids, err := Pids(id); !errors.Is(err, errTreeID) || pids != nil {
			t.Errorf("Pids(%q) = %v, %v, want nothing and errTreeID", id, pids, err)
		}
	}
	if err := Stop(tree.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, err := tree.Leader.Wait(); err != nil {
		t.Fatalf("reaping the leader Stop ended: %v", err)
	}
	reaped = true
	if u, err := Usage(tree.ID); !errors.Is(err, ErrStale) || u != (TreeUsage{}) {
		t.Errorf("Usage of a tree with no process left = %+v, %v, want nothing and ErrStale", u, err)
	}
	if pids, err := Pids(tree.ID); !errors.Is(err, ErrStale) || pids != nil {
		t.Errorf("Pids of a tree with no process left = %v, %v, want nothing and ErrStale", pids, err)
	}
}

// TestUsageOfATreeWhoseGroupNumberALaterProcessTookIsErrStale: on Linux and macOS, Usage and Pids
// of an id this process gave, whose leader's pid now names a process started at another time, are
// ErrStale and nothing, and stay so at the next read, while the live group of that number reads on
// under its own id.
//
// What it costs when this fails: once a tree is gone and a later program leads a group of the same
// number, Usage and Pids read that program's processes as the tree's, and a caller acts on them.
func TestUsageOfATreeWhoseGroupNumberALaterProcessTookIsErrStale(t *testing.T) {
	t.Parallel()
	tree := startShTree(t, "exec sleep 600", nil)
	parts := strings.Split(string(tree.ID), ".")
	born, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil {
		t.Fatalf("Start gave %q, whose start is not a count: %v", tree.ID, err)
	}
	parts[1] = strconv.FormatUint(born+1, 10)
	earlier := TreeID(strings.Join(parts, "."))
	given(earlier) // as if this process had started a tree at that number that is gone now
	for read := range 2 {
		if u, err := Usage(earlier); !errors.Is(err, ErrStale) || u != (TreeUsage{}) {
			t.Errorf("read %d: Usage of a tree whose number a later process took = %+v, %v, want nothing and ErrStale", read, u, err)
		}
		if pids, err := Pids(earlier); !errors.Is(err, ErrStale) || pids != nil {
			t.Errorf("read %d: Pids of a tree whose number a later process took = %v, %v, want nothing and ErrStale", read, pids, err)
		}
	}
	if u, err := Usage(tree.ID); err != nil || u.Live != 1 {
		t.Errorf("Usage of the live tree of that number = %+v, %v, want 1 live", u, err)
	}
}
