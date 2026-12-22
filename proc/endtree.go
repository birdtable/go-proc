package proc

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

// TreeProcess is one process of a tree EndTree or EndTreeID ended, or tried to: its pid and its start
// time as this system reads one, so a process that took the pid later is told apart from it. Born is
// in clock ticks since boot on Linux, in microseconds from 1970 on macOS, and in 100 ns intervals from
// 1601, the process's creation time, on Windows. It means nothing across systems or boots.
type TreeProcess struct {
	Pid  int
	Born uint64
}

// TreeEnd is what EndTree or EndTreeID did: Signalled is each process it sent a signal to, or ended,
// and Alive each process of the tree still running after the last kill and its wait. Each list is
// in pid order. A zombie, a process that has exited and waits for its parent's reap, is not alive.
type TreeEnd struct {
	Signalled []TreeProcess
	Alive     []TreeProcess
}

// errTreeHoldsCaller is a tree that holds the process that asked to end it: ending it would end the
// caller, so nothing was signalled.
var errTreeHoldsCaller = errors.New("proc: the tree holds this process, so ending it would end the caller, and nothing was signalled")

// endSettle is how long the ending waits after the kill for the killed to exit.
const endSettle = 5 * time.Second

// errEndRoot is EndTree of a pid that names no process a signal may go to by itself, or of a grace below 0.
var errEndRoot = errors.New("proc: the pid is below 2 or is this process, or the grace is below 0, and nothing was signalled")

// EndTree ends the process pid and every process descended from it, across process groups and
// sessions, and on Unix the process group pid leads, if it leads one that is not the caller's. It is
// for a program the caller started, by Run or by any other start: pid is read when EndTree is called,
// so a pid already reaped and taken by another process names that one, as with any kill by pid.
//
// Before anything is signalled it reads the whole tree, each process by its pid and its start time:
// once a parent dies, its children are given to another parent (init, launchd or a subreaper on Unix)
// and no read finds them through it. A process that took a pid is not sent a signal once its start time
// differs from the read's; on Unix one that took it between that check and the kill is (a pidfd would
// close that window on Linux), and Windows checks and ends by one handle. On Unix each process
// gets SIGTERM, then, once grace has passed or every one has ended, the tree is read again, each new
// child of a process of the first read is added, and each gets SIGKILL. The group gets each signal
// too, while pid still leads it with the start time read. On Linux, with the SIGKILL, each cgroup
// Run made for a run that a process of the tree is in is ended whole by its cgroup.kill, unless the
// caller is in it or below it. On Windows, where a program with no console can be sent nothing it may
// catch, each is ended by TerminateProcess at once and grace is not waited. A tree that holds the
// caller is refused, and so is a pid below 2, the caller's own, and a grace below 0; none signals
// anything. A pid no process has is ErrStale.
//
// What it cannot reach: a process that left the tree before the first read, by a double fork whose
// middle process had already exited, or after every ancestor of it in the tree had exited, so init,
// launchd or a subreaper took it; a process another user runs, which answers EPERM on Unix and cannot
// be opened on Windows; on Linux one that a mount of /proc with hidepid hides; on Windows a process a
// system service starts on the tree's behalf (WMI, Task Scheduler). docs/proc.md says each system's own.
// A process still alive after the kill and a wait of up to five seconds is in TreeEnd.Alive, with an
// error that counts them. On Windows a process is alive until it has ended: one still in its exit,
// its exit code set already, is waited for, and is in Alive where it outlasts the wait.
func EndTree(pid int, grace time.Duration) (TreeEnd, error) {
	return endTree(pid, grace)
}

// EndTreeID is EndTree of the tree id names, as Start gave it, from this process or another: its
// leader's tree, found under Stop's guard. An id Stop refuses is refused here, and one Stop would answer
// ErrStale for is ErrStale here; neither signals anything. On Unix the leader's process group is
// signalled too while the guard holds; on Windows the tree's Job Object is ended too, with each
// process descended from one of its processes that is outside it.
func EndTreeID(id TreeID, grace time.Duration) (TreeEnd, error) {
	return endTreeID(id, grace)
}

// tabEntry is one process of a read of the system's processes: its parent, its process group (0
// where the system has none), its start time, and whether it has exited.
type tabEntry struct {
	ppid, pgid int
	born       uint64
	dead       bool
}

// treeOf is the tree in tab under root, which tab must hold with the start time born, or nothing:
// root, each process whose parent is one of the tree with the start time that parent was read with,
// and, where group is set, each process of root's process group. Windows's parent links name a pid
// alone, which a process born later may hold, so a child is the tree's only once it started no earlier
// than its parent (later is set there).
func treeOf(tab map[int]tabEntry, root int, born uint64, group, later bool) map[int]uint64 {
	if e, ok := tab[root]; !ok || e.born != born {
		return map[int]uint64{}
	}
	tree := map[int]uint64{root: born}
	for pid, e := range tab {
		if group && e.pgid == root {
			tree[pid] = e.born
		}
	}
	return grown(tab, tree, later)
}

// grown is tree with every process of tab added whose parent is in tree with the start time tree
// holds for it, to the last generation.
func grown(tab map[int]tabEntry, tree map[int]uint64, later bool) map[int]uint64 {
	for added := true; added; {
		added = false
		for pid, e := range tab {
			pb, ok := tree[e.ppid]
			if _, in := tree[pid]; in || !ok || pid == e.ppid || tab[e.ppid].born != pb || later && e.born < pb {
				continue
			}
			tree[pid] = e.born
			added = true
		}
	}
	return tree
}

// reusedParents is tab with no parent, 0, for each process whose parent's pid names a process born
// after it: Windows keeps a parent's pid after the parent exits and gives the pid to a new process,
// so the link names that process, not the parent. grown's later leaves out the same children.
func reusedParents(tab map[int]tabEntry) map[int]tabEntry {
	for pid, e := range tab {
		if p, ok := tab[e.ppid]; ok && p.born > e.born {
			e.ppid = 0
			tab[pid] = e
		}
	}
	return tab
}

// sentBy is whether an end that answered err sent anything, and its error: none where gone is set
// (ESRCH, EPERM, or Windows's ERROR_ACCESS_DENIED for a process already exiting).
func sentBy(err error, gone bool) (bool, error) {
	if gone {
		return false, nil
	}
	return err == nil, err
}

// byPid is tree as TreeProcesses in pid order.
func byPid(tree map[int]uint64) []TreeProcess {
	out := make([]TreeProcess, 0, len(tree))
	for _, pid := range slices.Sorted(maps.Keys(tree)) {
		out = append(out, TreeProcess{Pid: pid, Born: tree[pid]})
	}
	return out
}

// endedSteps is how the ending's steps are done on a system: table reads every process, alive is
// whether a process still runs with a start time, end ends one (asks it to stop, where term is set)
// while it has that start time, and says whether it was sent anything, group signals a root's group
// while its guard holds, or ends a job, whole ends with the kill each container that holds a tree's
// processes alone, where the system has one, pause waits a little and now reads the clock; later is
// treeOf's. A test of the package gives stand-ins.
type endedSteps struct {
	table func() (map[int]tabEntry, error)
	alive func(pid int, born uint64) bool
	end   func(pid int, born uint64, term bool) (bool, error)
	group func(term bool) error
	whole func(tree map[int]uint64) error
	pause func()
	now   func() time.Time
	later bool
}

// errTreeLives is a tree with a process still alive once the last kill has had its wait.
var errTreeLives = errors.New("a process of the tree was still alive after the kill, so it may run on")

// endPlan is what an ending is asked: what names the tree in an error, term whether to ask before the
// kill, self the caller, whose tree is refused, grace how long the ask has, and settle how long the
// kill has.
type endPlan struct {
	what          string
	term          bool
	self          int
	grace, settle time.Duration
}

// endAll is the ending of the tree start finds in a read of s.table, refused when it holds self or is
// empty: each process sent the asking end where term is set, then, once grace has passed or none is
// alive, the tree read again with each new descendant added, each sent the killing end, and a wait of
// up to settle for each to exit. what names the tree in an error.
func endAll(s endedSteps, start func(map[int]tabEntry) map[int]uint64, p endPlan) (TreeEnd, error) {
	what, term, self, grace, settle := p.what, p.term, p.self, p.grace, p.settle
	tab, err := s.table()
	if err != nil {
		return TreeEnd{}, fmt.Errorf("proc: reading the processes of %s: %w", what, err)
	}
	tree := start(tab)
	if len(tree) == 0 {
		return TreeEnd{}, errStale
	}
	if _, in := tree[self]; in {
		return TreeEnd{}, errTreeHoldsCaller
	}
	signalled := map[int]uint64{}
	var errs []error
	send := func(term bool) {
		for _, pid := range slices.Sorted(maps.Keys(tree)) {
			sent, err := s.end(pid, tree[pid], term)
			if sent {
				signalled[pid] = tree[pid]
			}
			errs = append(errs, err)
		}
		if s.group != nil {
			errs = append(errs, s.group(term))
		}
		if !term && s.whole != nil {
			errs = append(errs, s.whole(tree))
		}
	}
	if term {
		send(true)
		s.waitFor(tree, s.now().Add(grace))
	}
	tab, err = s.table()
	if err == nil {
		tree = grown(tab, tree, s.later)
	}
	errs = append(errs, err)
	send(false)
	s.waitFor(tree, s.now().Add(settle))
	alive := map[int]uint64{}
	for pid, b := range tree {
		if s.alive(pid, b) {
			alive[pid] = b
		}
	}
	end := TreeEnd{Signalled: byPid(signalled), Alive: byPid(alive)}
	if len(alive) > 0 {
		errs = append(errs, fmt.Errorf("%w: %d processes", errTreeLives, len(alive)))
	}
	if err := errors.Join(errs...); err != nil {
		return end, fmt.Errorf("proc: ending %s: %w", what, err)
	}
	return end, nil
}

// waitFor pauses until no process of tree is alive or deadline has passed.
func (s endedSteps) waitFor(tree map[int]uint64, deadline time.Time) {
	for s.now().Before(deadline) && slices.ContainsFunc(slices.Collect(maps.Keys(tree)), func(pid int) bool { return s.alive(pid, tree[pid]) }) {
		s.pause()
	}
}
