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
// children a process forks once asked to stop, how many reads of whether a process is alive are still
// to fail, each one where below 0, and the ends each got.
type standIn struct {
	tab      map[int]tabEntry
	stubborn map[int]bool
	forks    map[int]int
	fails    map[int]int
	ends     []string
	clock    time.Time
}

// errStandInEntry is a stand-in read of one process that fails.
var errStandInEntry = errors.New("a stand-in read of a process failed")

func (s *standIn) steps() endedSteps {
	alive := func(pid int, born uint64) (bool, error) {
		if n := s.fails[pid]; n != 0 {
			s.fails[pid] = n - 1
			return true, asUnread(pid, errStandInEntry)
		}
		e, ok := s.tab[pid]
		return ok && e.born == born && !e.dead, nil
	}
	return endedSteps{
		table: func() (map[int]tabEntry, error) { return maps.Clone(s.tab), nil },
		alive: alive,
		end: func(pid int, born uint64, term bool) (bool, error) {
			if is, err := alive(pid, born); !is || err != nil {
				return false, err
			}
			e := s.tab[pid]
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

// TestEndAllCountsAProcessItCannotReadAsAlive: a process of the tree whose state cannot be read is
// sent nothing until it can be. One that reads at the next try is ended, by the SIGTERM where the
// grace is still on, with no error; one that never reads is in Alive, and the error holds its read's.
// The controls: with each read passing both are ended, and one that has gone since the tree was read
// is sent nothing and is no error.
//
// What it costs when this fails: a caller with no file descriptor left is told that a tree has ended
// which nobody signalled, or a signal goes to a pid nobody checked.
func TestEndAllCountsAProcessItCannotReadAsAlive(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fails int
		gone  bool
		term  bool
		ends  []string
		alive []TreeProcess
	}{
		"each read passes":               {ends: []string{"kill 2", "kill 3"}},
		"gone":                           {gone: true, ends: []string{"kill 2"}},
		"read at the next try":           {fails: 1, ends: []string{"kill 2", "kill 3"}},
		"read at the next try, in grace": {fails: 1, term: true, ends: []string{"term 2", "term 3"}},
		"never read":                     {fails: -1, ends: []string{"kill 2"}, alive: []TreeProcess{{3, 30}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &standIn{
				tab:   map[int]tabEntry{2: {ppid: 1, born: 20}, 3: {ppid: 2, born: 30}},
				fails: map[int]int{3: c.fails},
			}
			steps := s.steps()
			read := steps.table
			steps.table = func() (map[int]tabEntry, error) {
				tab, err := read()
				if c.gone {
					delete(s.tab, 3) // gone once the tree is read
				}
				return tab, err
			}
			end, err := endAll(steps, func(tab map[int]tabEntry) map[int]uint64 { return treeOf(tab, 2, 20, false, false) },
				endPlan{what: "the tree", term: c.term, self: 99, grace: time.Second, settle: time.Second})
			if !slices.Equal(s.ends, c.ends) || !slices.Equal(end.Alive, c.alive) {
				t.Errorf("the ends sent = %v, Alive %v; want %v and %v", s.ends, end.Alive, c.ends, c.alive)
			}
			if unread := c.alive != nil; errors.Is(err, errStandInEntry) != unread || errors.Is(err, errTreeLives) != unread || !unread && err != nil {
				t.Errorf("endAll = %v, want the failed read and a tree that lives: %v", err, unread)
			}
		})
	}
}

// TestEndAllRefusesAFirstReadThatIsNotWhole: a first read of the processes that could not read one of
// them ends nothing and is the error, as the caller may be in the tree through that one, and is never
// ErrStale, though the one not read be the root. A caller that is the root's parent goes on with what
// was read, where that holds the root, and has the read's error too.
//
// What it costs when this fails: a caller ends itself with a tree it is in, or is told that a tree
// it could not read has ended before.
func TestEndAllRefusesAFirstReadThatIsNotWhole(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		root int
		part bool
		ends []string
	}{
		"the root read":                      {root: 2},
		"the root not read":                  {root: 7},
		"by the root's parent":               {root: 2, part: true, ends: []string{"kill 2", "kill 3"}},
		"by the root's parent, not read too": {root: 7, part: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &standIn{tab: map[int]tabEntry{2: {ppid: 1, born: 20}, 3: {ppid: 2, born: 30}}}
			steps := s.steps()
			steps.table = func() (map[int]tabEntry, error) { return maps.Clone(s.tab), asUnread(7, errStandInEntry) }
			end, err := endAll(steps, func(tab map[int]tabEntry) map[int]uint64 { return treeOf(tab, c.root, 20, false, false) },
				endPlan{what: "the tree", part: c.part, self: 99, settle: time.Second})
			if !errors.Is(err, errStandInEntry) || errors.Is(err, ErrStale) {
				t.Errorf("endAll = %v, want the failed read, and not ErrStale", err)
			}
			if !slices.Equal(s.ends, c.ends) || len(end.Signalled) != len(c.ends) || len(end.Alive) != 0 {
				t.Errorf("the ends sent = %v, and %+v; want %v", s.ends, end, c.ends)
			}
		})
	}
}

// TestEndAllReadsAgainForARootItCouldNotRead: a caller that is the root's parent, whose first read of
// the processes fails to read the root, reads them again within its settle and then ends the tree,
// with no error. One that may be in the tree, the control, reads them once and ends nothing.
//
// What it costs when this fails: one failed read of a program that has exited leaves all it started
// running.
func TestEndAllReadsAgainForARootItCouldNotRead(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		part  bool
		reads int
		ends  []string
	}{
		"by the root's parent":        {part: true, reads: 3, ends: []string{"kill 2", "kill 3"}},
		"by one that may be in there": {reads: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &standIn{tab: map[int]tabEntry{2: {ppid: 1, born: 20}, 3: {ppid: 2, born: 30}}}
			steps, reads := s.steps(), 0
			steps.table = func() (map[int]tabEntry, error) {
				tab := maps.Clone(s.tab)
				if reads++; reads == 1 {
					delete(tab, 2)
					return tab, asUnread(2, errStandInEntry)
				}
				return tab, nil
			}
			end, err := endAll(steps, func(tab map[int]tabEntry) map[int]uint64 { return treeOf(tab, 2, 20, false, false) },
				endPlan{what: "the tree", part: c.part, self: 99, settle: time.Second})
			if errors.Is(err, errStandInEntry) == c.part || c.part && err != nil {
				t.Errorf("endAll = %v, want the failed read only where it may not read again", err)
			}
			if reads != c.reads || !slices.Equal(s.ends, c.ends) || len(end.Alive) != 0 {
				t.Errorf("%d reads, the ends sent = %v, and %+v; want %d reads and %v", reads, s.ends, end, c.reads, c.ends)
			}
		})
	}
}

// TestAnEndAsksWhatTheLastOneCouldNotRead: a child that one end could not read, and that no read finds
// from the root once the root has exited, is asked by the next end of that tree: it is ended where it
// reads by then, with no error, and is in Alive with the read's error where it does not. A child it has
// forked since is asked too, though the SIGTERM ends its parent, and no later read finds it there.
//
// What it costs when this fails: a child in a session of its own runs on after one failed read, or what
// that child started does, and nothing says so.
func TestAnEndAsksWhatTheLastOneCouldNotRead(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fails  int
		forked bool // process 3 has a child by the next end, which sends the SIGTERM first
		ends   []string
		alive  []TreeProcess
	}{
		"read by the next end": {fails: 2, ends: []string{"kill 2", "kill 3"}},
		"with a child by then": {fails: 2, forked: true, ends: []string{"kill 2", "term 3", "term 4"}},
		"never read":           {fails: -1, ends: []string{"kill 2"}, alive: []TreeProcess{{3, 30}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &standIn{tab: map[int]tabEntry{2: {ppid: 1, born: 20}, 3: {ppid: 2, born: 30}}, fails: map[int]int{3: c.fails}}
			steps, missed := s.steps(), &endMissed{}
			steps.table = func() (map[int]tabEntry, error) {
				for pid, e := range s.tab {
					if s.tab[e.ppid].dead { // a process that has exited has no children: they are init's
						e.ppid = 1
						s.tab[pid] = e
					}
				}
				return maps.Clone(s.tab), nil
			}
			end := func(settle time.Duration, term bool) (TreeEnd, error) {
				return endAll(steps, func(tab map[int]tabEntry) map[int]uint64 { return treeOf(tab, 2, 20, false, false) },
					endPlan{what: "the tree", term: term, part: true, self: 99, grace: settle, settle: settle, missed: missed})
			}
			if got, err := end(0, false); !errors.Is(err, errStandInEntry) || !maps.Equal(missed.tree, map[int]uint64{3: 30}) {
				t.Errorf("the first end = %+v, %v, with %v missed; want the failed read, and process 3 missed", got, err, missed.tree)
			}
			if c.forked {
				s.tab[4] = tabEntry{ppid: 3, born: 40}
			}
			got, err := end(time.Second, c.forked)
			if !slices.Equal(s.ends, c.ends) || !slices.Equal(got.Alive, c.alive) {
				t.Errorf("the ends sent = %v, Alive %v; want %v and %v", s.ends, got.Alive, c.ends, c.alive)
			}
			if unread := c.alive != nil; errors.Is(err, errStandInEntry) != unread || !unread && err != nil {
				t.Errorf("the next end = %v, want the failed read: %v", err, unread)
			}
		})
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
