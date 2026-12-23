package proc

import (
	"errors"
	"maps"
	"os"
	"slices"
	"testing"
	"time"
)

// TestTreeOfCrossesGroupsAndSkipsATakenPid: the tree under a root holds each descendant whatever its
// group or session, holds the root's group where asked, and leaves out a process whose parent's pid
// was taken by another process since: the parent the table holds has another start time. With later
// set, a child that started before its parent is not that parent's.
func TestTreeOfCrossesGroupsAndSkipsATakenPid(t *testing.T) {
	t.Parallel()
	tab := map[int]tabEntry{
		10: {ppid: 1, pgid: 10, born: 100},
		11: {ppid: 10, pgid: 11, born: 110}, // a child in a group, and a session, of its own
		12: {ppid: 11, pgid: 12, born: 120}, // its child, in another again
		13: {ppid: 1, pgid: 10, born: 105},  // of the root's group, given to init
		14: {ppid: 1, pgid: 14, born: 90},   // not the tree's
		15: {ppid: 14, pgid: 14, born: 95},  // not the tree's
	}
	got := treeOf(tab, 10, 100, true, false)
	want := map[int]uint64{10: 100, 11: 110, 12: 120, 13: 105}
	if !maps.Equal(got, want) {
		t.Errorf("treeOf with the group = %v, want %v", got, want)
	}
	delete(want, 13)
	if got := treeOf(tab, 10, 100, false, false); !maps.Equal(got, want) {
		t.Errorf("treeOf without the group = %v, want %v", got, want)
	}
	if got := treeOf(tab, 10, 101, true, false); len(got) != 0 {
		t.Errorf("treeOf of a root with another start time = %v, want none", got)
	}
	// The root's pid read again with its first start time, while its child lists a parent born later.
	tab[16] = tabEntry{ppid: 10, pgid: 16, born: 50}
	if got := treeOf(tab, 10, 100, false, true); got[16] != 0 {
		t.Errorf("with later, a child born before its parent is in the tree: %v", got)
	}
	if got := grown(tab, map[int]uint64{11: 111}, false); len(got) != 1 {
		t.Errorf("grown from a parent whose start time changed = %v, want it alone", got)
	}
}

// standIn is a system of processes for endAll: each pid's entry, whether a SIGTERM ends it, the
// children a process forks once asked to stop, and the ends each got.
type standIn struct {
	tab      map[int]tabEntry
	stubborn map[int]bool
	forks    map[int]int
	ends     []string
	clock    time.Time
}

func (s *standIn) steps() endedSteps {
	return endedSteps{
		table: func() (map[int]tabEntry, error) { return maps.Clone(s.tab), nil },
		alive: func(pid int, born uint64) (bool, error) {
			e, ok := s.tab[pid]
			return ok && e.born == born && !e.dead, nil
		},
		end: func(pid int, born uint64, term bool) (bool, error) {
			e, ok := s.tab[pid]
			if !ok || e.born != born || e.dead {
				return false, nil
			}
			word := "kill"
			if term {
				word = "term"
			}
			s.ends = append(s.ends, word+" "+string(rune('0'+pid%10)))
			if child, ok := s.forks[pid]; ok && term {
				s.tab[child] = tabEntry{ppid: pid, born: 900}
			}
			if !term || !s.stubborn[pid] {
				e.dead = true
				s.tab[pid] = e
			}
			return true, nil
		},
		pause: func() { s.clock = s.clock.Add(time.Millisecond) },
		now:   func() time.Time { return s.clock },
	}
}

// TestEndAllTermsThenKillsWhatIsLeftAndWhatForked: each process gets SIGTERM, then, after the grace,
// one that ignored it and one forked since get SIGKILL, and none is left alive. A pid taken since the
// read, with another start time, is sent nothing.
func TestEndAllTermsThenKillsWhatIsLeftAndWhatForked(t *testing.T) {
	t.Parallel()
	s := &standIn{
		tab:      map[int]tabEntry{2: {ppid: 1, born: 20}, 3: {ppid: 2, born: 30}, 4: {ppid: 2, born: 40}},
		stubborn: map[int]bool{3: true},
		forks:    map[int]int{3: 5},
	}
	steps := s.steps()
	read := steps.table
	steps.table = func() (map[int]tabEntry, error) {
		tab, err := read()
		if e, ok := s.tab[4]; ok && !e.dead {
			s.tab[4] = tabEntry{ppid: 1, born: 41} // pid 4 taken by another process once the tree is read
		}
		return tab, err
	}
	end, err := endAll(steps, func(tab map[int]tabEntry) map[int]uint64 { return treeOf(tab, 2, 20, false, false) }, endPlan{what: "the tree", term: true, self: 99, grace: time.Second, settle: time.Second})
	if err != nil {
		t.Fatalf("endAll = %v", err)
	}
	if want := []string{"term 2", "term 3", "kill 3", "kill 5"}; !slices.Equal(s.ends, want) {
		t.Errorf("the ends sent = %v, want %v", s.ends, want)
	}
	if want := []TreeProcess{{2, 20}, {3, 30}, {5, 900}}; !slices.Equal(end.Signalled, want) {
		t.Errorf("Signalled = %v, want %v", end.Signalled, want)
	}
	if len(end.Alive) != 0 || s.tab[4].dead {
		t.Errorf("Alive = %v, and the process that took pid 4 dead: %v", end.Alive, s.tab[4].dead)
	}
	if got := s.clock.Sub(time.Time{}); got < time.Second {
		t.Errorf("the kill came after %v, before the grace", got)
	}
}

// TestEndAllRefusesATreeThatHoldsTheCaller: a tree that holds the caller is refused before anything is
// sent, and a root the read does not find is ErrStale; a process that outlives the kill is in Alive,
// with an error.
func TestEndAllRefusesATreeThatHoldsTheCaller(t *testing.T) {
	t.Parallel()
	s := &standIn{tab: map[int]tabEntry{2: {ppid: 1, born: 20}, 3: {ppid: 2, born: 30}}}
	under := func(root int, born uint64) func(map[int]tabEntry) map[int]uint64 {
		return func(tab map[int]tabEntry) map[int]uint64 { return treeOf(tab, root, born, false, false) }
	}
	if _, err := endAll(s.steps(), under(2, 20), endPlan{what: "the tree", term: true, self: 3}); !errors.Is(err, errTreeHoldsCaller) || len(s.ends) != 0 {
		t.Errorf("endAll of a tree that holds the caller = %v, with %v sent", err, s.ends)
	}
	if _, err := endAll(s.steps(), under(2, 21), endPlan{what: "the tree", term: true, self: 9}); !errors.Is(err, ErrStale) || len(s.ends) != 0 {
		t.Errorf("endAll of a root with another start time = %v, with %v sent", err, s.ends)
	}
	steps := s.steps()
	steps.end = func(int, uint64, bool) (bool, error) { return true, nil } // sent, and nothing ends
	end, err := endAll(steps, under(2, 20), endPlan{what: "the tree", self: 9, settle: time.Millisecond})
	if !errors.Is(err, errTreeLives) || len(end.Alive) != 2 {
		t.Errorf("endAll of a tree that outlives its kill = %v, Alive %v", err, end.Alive)
	}
}

// TestEndTreeRefusesAPidItMayNotEnd: a pid below 2, this process's own and a grace below 0 are refused
// before anything is read.
func TestEndTreeRefusesAPidItMayNotEnd(t *testing.T) {
	t.Parallel()
	for _, pid := range []int{-1, 0, 1, os.Getpid()} {
		if _, err := EndTree(pid, time.Second); !errors.Is(err, errEndRoot) {
			t.Errorf("EndTree(%d) = %v, want the refusal", pid, err)
		}
	}
	if _, err := EndTree(os.Getpid()+1, -time.Second); !errors.Is(err, errEndRoot) {
		t.Errorf("EndTree with a grace below 0 = %v, want the refusal", err)
	}
	if _, err := EndTreeID("1.2", -time.Second); !errors.Is(err, errEndRoot) {
		t.Errorf("EndTreeID with a grace below 0 = %v, want the refusal", err)
	}
}

// TestSentByCountsNoEndThatFoundTheProcessGone: an end that answered nil sent something; one whose
// process had gone, may not be signalled, or was refused as already exiting (gone) sent nothing and
// is no error; any other refusal sent nothing and is its error. A process sent nothing is not in
// TreeEnd.Signalled.
func TestSentByCountsNoEndThatFoundTheProcessGone(t *testing.T) {
	t.Parallel()
	refused := errors.New("refused")
	for _, c := range []struct {
		name string
		err  error
		gone bool
		sent bool
		want error
	}{
		{"an end that answered nil", nil, false, true, nil},
		{"a process gone, not signalled or exiting", refused, true, false, nil},
		{"any other refusal", refused, false, false, refused},
	} {
		if sent, err := sentBy(c.err, c.gone); sent != c.sent || !errors.Is(err, c.want) || (c.want == nil && err != nil) {
			t.Errorf("%s: sentBy = %v, %v, want %v, %v", c.name, sent, err, c.sent, c.want)
		}
	}
}

// TestReusedParentsLeavesNoParentThatWasBornAfterItsChild: a process whose parent's pid names a
// process born after it has no parent, 0; one whose parent was born no later than it, or whose
// parent's pid no read process holds, keeps the pid it read.
//
// What it costs when this fails: on Windows, which gives an exited parent's pid to a new process, a
// run's memory set holds that new process's children, which are none of the run's.
func TestReusedParentsLeavesNoParentThatWasBornAfterItsChild(t *testing.T) {
	t.Parallel()
	tab := map[int]tabEntry{10: {born: 100}, 20: {ppid: 10, born: 50}, 30: {ppid: 10, born: 100}, 40: {ppid: 10, born: 150}, 50: {ppid: 99, born: 1}}
	want := map[int]tabEntry{10: {born: 100}, 20: {born: 50}, 30: {ppid: 10, born: 100}, 40: {ppid: 10, born: 150}, 50: {ppid: 99, born: 1}}
	if got := reusedParents(tab); !maps.Equal(got, want) {
		t.Errorf("reusedParents = %v, want %v", got, want)
	}
}
