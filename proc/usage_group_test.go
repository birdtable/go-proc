//go:build linux || darwin

package proc

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// reads is how many times a test of Usage reads a tree for a change it waits on, a busy child's
// CPU or a child's exit, before it fails: each read is one Table, some milliseconds, so a few
// seconds in all.
const reads = 3000

// startShTree starts /bin/sh -c script as a tree, and once the test ends kills what is left of the
// tree's group and reaps the leader, unless reaped is set. A test sets it once its Wait has returned,
// whatever that gave: with the leader reaped, the group's id may be another group's, so nothing is
// sent, and what the script left ends itself.
//
// A Detached tree outlives its parent by design, so a test binary killed before its cleanups run (a
// -timeout panic, a killed run, Ctrl-C) leaves the tree running. Every script given here therefore
// ends itself within 60 seconds, its spin or sleep bounded in the script, so that such a tree is gone
// a minute later whether the cleanup ran or not.
func startShTree(t *testing.T, script string, reaped *bool) Tree {
	t.Helper()
	tree, err := Start(Detached{Path: "/bin/sh", Args: []string{"-c", script}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if reaped != nil && *reaped {
			return
		}
		endGroup(tree.Leader.Pid())
		_, _ = tree.Leader.Wait() // a leader killed above is only reaped here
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
	tree := startShTree(t, "while :; do :; done & sleep 60; kill $!", nil)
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
	tree := startShTree(t, "(i=0; while [ $i -lt 400000 ]; do i=$((i+1)); done) & wait; exec sleep 60", nil)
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
	tree := startShTree(t, "sleep 60 & sleep 60 & wait", nil)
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
	tree := startShTree(t, "sleep 60 &", &reaped)
	state, err := tree.Leader.Wait()
	reaped = true
	if err != nil || !state.Success() {
		t.Fatalf("the leader: %v, %v, want it to exit 0", state, err)
	}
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
	tree := startShTree(t, "exec sleep 60", &reaped)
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
	_, err := tree.Leader.Wait()
	reaped = true
	if err != nil {
		t.Fatalf("reaping the leader Stop ended: %v", err)
	}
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
	tree := startShTree(t, "exec sleep 60", nil)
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

// TestUsageReadsATreeForegroundGave: on Linux and macOS, Usage and Pids of the id Foreground's
// Started is handed, read from that hook, answer with the program Foreground started live, alone.
//
// What it costs when this fails: every read of a tree a Foreground run gave is refused, so a caller
// that watches its run for work reads it as unread, with nothing to say why.
func TestUsageReadsATreeForegroundGave(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var (
		u          TreeUsage
		pids       []int
		leader     int
		uErr, pErr error
	)
	_, err := Foreground(ctx, Fore{Path: "/bin/sh", Args: []string{"-c", "exec sleep 60"}, Forward: []os.Signal{}, Left: -time.Second,
		Started: func(id TreeID) error {
			defer cancel()
			leader, _, _, _ = parseTreeID(id)
			u, uErr = Usage(id)
			pids, pErr = Pids(id)
			return nil
		}})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Foreground: %v, want the context's end, which Started cancelled", err)
	}
	if uErr != nil || u.Live != 1 {
		t.Errorf("Usage from Started = %+v, %v, want 1 live", u, uErr)
	}
	if pErr != nil || !slices.Equal(pids, []int{leader}) {
		t.Errorf("Pids from Started = %v, %v, want the leader %d alone", pids, pErr, leader)
	}
}

// fakeTree keeps id as Start's, for a test that reads it from a listing of its own, and lets it go
// once the test ends.
func fakeTree(t *testing.T, id TreeID) {
	t.Helper()
	given(id)
	t.Cleanup(func() {
		treeReads.Lock()
		defer treeReads.Unlock()
		delete(treeReads.trees, id)
	})
}

// TestUsageCountsAMemberWhoseCPUIsRefusedAsUnread: on Linux and macOS, a listing of a tree whose
// leader's CPU is read and whose child's is refused, as macOS refuses another user's process to a
// caller that isn't root, reads 2 live, 1 Unread, and the leader's CPU alone.
//
// What it costs when this fails: a tree whose work runs as another user reads a CPU that never
// moves with nothing to say it was not read, so a caller reads a working tree as stalled.
func TestUsageCountsAMemberWhoseCPUIsRefusedAsUnread(t *testing.T) {
	t.Parallel()
	const id = TreeID("4242.7")
	fakeTree(t, id)
	list := func() (map[int]Proc, error) {
		return map[int]Proc{
			4242: {PID: 4242, Group: 4242, Born: Born{count: 7}, CPU: time.Second, CPURead: true},
			4243: {PID: 4243, Group: 4242, Born: Born{count: 9}, CPU: time.Hour},
			4244: {PID: 4244, Group: 1, Born: Born{count: 9}, CPU: time.Minute, CPURead: true},
		}, nil
	}
	u, err := usageWith(id, list, func(int) bool { return true })
	if err != nil || u != (TreeUsage{CPU: time.Second, Live: 2, Unread: 1}) {
		t.Errorf("Usage with one member's CPU refused = %+v, %v, want CPU 1s, 2 live, 1 unread", u, err)
	}
}

// TestUsageOfAGroupTheListingHidesIsLiveNotErrStale: on Linux and macOS, a listing that shows no
// process of the tree's group, while kill(-pgid, 0) answers that one is in it, as for another
// user's processes under hidepid, reads 0 live and no error, and the tree reads on; once the probe
// also answers none, it is ErrStale.
//
// What it costs when this fails: a tree whose processes the system hides from the caller reads as
// gone, for good, while it runs, so the caller stops watching it and never reads it again.
func TestUsageOfAGroupTheListingHidesIsLiveNotErrStale(t *testing.T) {
	t.Parallel()
	const id = TreeID("4242.8")
	fakeTree(t, id)
	empty := func() (map[int]Proc, error) { return map[int]Proc{}, nil }
	asked := 0
	lives := true
	probe := func(pgid int) bool {
		if pgid == 4242 {
			asked++
		}
		return lives
	}
	for read := range 2 {
		if u, err := usageWith(id, empty, probe); err != nil || u != (TreeUsage{}) {
			t.Errorf("read %d: Usage of a group the listing hides = %+v, %v, want 0 live and no error", read, u, err)
		}
	}
	if asked != 2 {
		t.Errorf("the probe was asked of group 4242 %d times, want once at each read", asked)
	}
	lives = false
	if u, err := usageWith(id, empty, probe); !errors.Is(err, ErrStale) || u != (TreeUsage{}) {
		t.Errorf("Usage once the probe answers none = %+v, %v, want nothing and ErrStale", u, err)
	}
}

// TestUsageOfATreeWhoseMembersComeAndGoKeepsTheLiveCount: on Linux and macOS, a tree read from
// listings that each show its leader and one short-lived child, a new one each read, keeps an entry
// for its two live members and no more, read after read.
//
// What it costs when this fails: a build tree that runs thousands of short-lived compilers keeps an
// entry for every one of them for the tree's life, so a long-lived caller's memory grows with the
// work its trees did and not with what runs.
func TestUsageOfATreeWhoseMembersComeAndGoKeepsTheLiveCount(t *testing.T) {
	t.Parallel()
	const id = TreeID("4242.10")
	fakeTree(t, id)
	for child := range 1000 {
		list := func() (map[int]Proc, error) {
			return map[int]Proc{
				4242:           {PID: 4242, Group: 4242, Born: Born{count: 10}, CPU: time.Second, CPURead: true},
				5000 + child%7: {PID: 5000 + child%7, Group: 4242, Born: Born{count: uint64(11 + child)}, CPU: time.Millisecond, CPURead: true},
			}, nil
		}
		if _, err := usageWith(id, list, func(int) bool { return true }); err != nil {
			t.Fatalf("read %d: Usage: %v", child, err)
		}
		treeReads.Lock()
		kept := len(treeReads.trees[id].cpu)
		treeReads.Unlock()
		if kept != 2 {
			t.Fatalf("read %d: the tree keeps %d member entries, want its 2 live members'", child, kept)
		}
	}
}

// TestUsageOfATreeKeepsTheLastReadOfAMemberThatEnded: on Linux and macOS, a tree read from a listing
// of its leader and a child, then from one of the leader alone, then of the leader and a new child at
// the first child's pid, reads at each read the CPU of every member it has seen, the ended child's
// last read included, so it never falls.
//
// What it costs when this fails: a tree's CPU time falls when a process of it ends, so a caller that
// reads the growth between two reads reads a negative or a zero for a tree that worked.
func TestUsageOfATreeKeepsTheLastReadOfAMemberThatEnded(t *testing.T) {
	t.Parallel()
	const id = TreeID("4242.20")
	fakeTree(t, id)
	leader := Proc{PID: 4242, Group: 4242, Born: Born{count: 20}, CPU: time.Second, CPURead: true}
	for _, read := range []struct {
		name  string
		procs map[int]Proc
		want  TreeUsage
	}{
		{"leader and child", map[int]Proc{4242: leader, 4243: {PID: 4243, Group: 4242, Born: Born{count: 21}, CPU: 2 * time.Second, CPURead: true}}, TreeUsage{CPU: 3 * time.Second, Live: 2}},
		{"the child ended", map[int]Proc{4242: leader}, TreeUsage{CPU: 3 * time.Second, Live: 1}},
		{"a new child at its pid", map[int]Proc{4242: leader, 4243: {PID: 4243, Group: 4242, Born: Born{count: 22}, CPU: 4 * time.Second, CPURead: true}}, TreeUsage{CPU: 7 * time.Second, Live: 2}},
		{"the new child ended", map[int]Proc{4242: leader}, TreeUsage{CPU: 7 * time.Second, Live: 1}},
	} {
		list := func() (map[int]Proc, error) { return read.procs, nil }
		if u, err := usageWith(id, list, func(int) bool { return true }); err != nil || u != read.want {
			t.Errorf("%s: Usage = %+v, %v, want %+v", read.name, u, err, read.want)
		}
	}
}
