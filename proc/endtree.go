package proc

import (
	"errors"
	"fmt"
	"iter"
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
// in pid order. A zombie, a process that has exited and waits for its parent's reap, is not alive. On
// Unix one whose state could not be read, for another reason than that it has gone, is in Alive: it
// may run on.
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
//
// On Unix a process whose state cannot be read, as when this process has no file descriptor left, is
// not taken for one that has ended: it is sent nothing, as its pid could be another's, and is asked
// again while the ending waits. One that reads by then is ended, with no error; one that never does is
// in TreeEnd.Alive, and the error holds the read's. A process hidepid hides reads as one that has gone,
// and cannot be told from it. On Linux, where the first read of the system's processes could not read
// one of them, for another reason than that it has gone or may not be read, EndTree refuses with that
// read's error, and nothing was signalled: the caller could be in the tree through that process. Where
// the second read, before the kill, is the one that missed a process, its error is given though every
// process it did read has ended and Alive is empty: a new child may have been missed.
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

// entryRead reads one process by its pid, below a proc mount where the system has one: processEntry,
// or the stand-in a test of the package gives.
type entryRead func(procRoot, int) (tabEntry, error)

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

// errUnread is a process whose state could not be read, for another reason than that it has gone:
// whether it still runs is not known, so it counts as alive, and is sent nothing.
var errUnread = errors.New("a process's state could not be read, so it may run on")

// asUnread is err, the failed read of process pid, as an errUnread.
func asUnread(pid int, err error) error { return fmt.Errorf("%w: process %d: %w", errUnread, pid, err) }

// endedSteps is how the ending's steps are done on a system: table reads every process, and gives
// those it read beside an errUnread for one it could not, alive is whether a process still runs with
// a start time, true with an errUnread where that could not be read, end ends one (asks it to stop,
// where term is set) while it has that start time, and says whether it was sent anything, nothing
// with an errUnread, group signals a root's group
// while its guard holds, or ends a job, whole ends with the kill each container that holds a tree's
// processes alone, where the system has one, pause waits a little and now reads the clock; later is
// treeOf's. A test of the package gives stand-ins.
type endedSteps struct {
	table func() (map[int]tabEntry, error)
	alive func(pid int, born uint64) (bool, error)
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
// kill, self the caller, whose tree is refused, grace how long the ask has, settle how long the
// kill has, and part whether a first read that could not read each process is gone on with, where it
// holds the root. It is for a caller that is the root's own parent: another may be in the tree
// through the very process that was not read. missed, where not nil, is what the ends of one tree tell
// each other.
type endPlan struct {
	what          string
	term, part    bool
	self          int
	grace, settle time.Duration
	missed        *endMissed
}

// endMissed is what an end of a tree could not read, for the next end of it: tree, each process still
// alive that it could not read when it was last to be sent something or looked at, which the next end
// asks too, with each process its first read has under it, as once the root has exited no read finds them
// from there; err, those failed reads, or why the end was refused, and reads, its reads of all processes
// that failed or were not whole, both of which the next one takes back; and rest, its other errors, which none does.
type endMissed struct {
	tree             map[int]uint64
	err, reads, rest error
}

// endAll is the ending of the tree start finds in a read of s.table, refused when it holds self or is
// empty: each process sent the asking end where term is set, then, once grace has passed or none is
// alive, the tree read again with each new descendant added, each sent the killing end, and a wait of
// up to settle for each to exit. A process whose state could not be read is sent nothing, and is asked
// again after each pause of either wait, so one that reads by then is ended: its failed read is an
// error only where it is in Alive at the end. what names the tree in an error.
func endAll(s endedSteps, start func(map[int]tabEntry) map[int]uint64, p endPlan) (TreeEnd, error) {
	tree, first := s.firstTree(start, &p)
	if tree == nil {
		if p.missed != nil {
			*p.missed = endMissed{tree: p.missed.tree, err: first}
		}
		return TreeEnd{}, first
	}
	signalled, unread := map[int]uint64{}, map[int]error{}
	var errs []error
	ask := func(pids iter.Seq[int], term bool) {
		for _, pid := range slices.Sorted(pids) {
			sent, err := s.ask(unread, pid, tree[pid], term)
			if sent {
				signalled[pid] = tree[pid]
			}
			errs = append(errs, err)
		}
	}
	send := func(term bool) {
		ask(maps.Keys(tree), term)
		if s.group != nil {
			errs = append(errs, s.group(term))
		}
		if !term && s.whole != nil {
			errs = append(errs, s.whole(tree))
		}
	}
	if p.term {
		send(true)
		s.waitFor(tree, s.now().Add(p.grace), func() { ask(maps.Keys(unread), true) })
	}
	tab, second := s.read(p.part)
	if second == nil || errors.Is(second, errUnread) {
		tree = grown(tab, tree, s.later)
	}
	send(false)
	s.waitFor(tree, s.now().Add(p.settle), func() { ask(maps.Keys(unread), false) })
	alive, err := s.look(tree, unread)
	if p.missed != nil {
		missed := maps.Clone(alive)
		maps.DeleteFunc(missed, func(pid int, _ uint64) bool { return unread[pid] == nil })
		*p.missed = endMissed{tree: missed, err: err, reads: errors.Join(first, second), rest: errors.Join(errs...)}
	}
	errs = append(errs, first, second, err)
	end := TreeEnd{Signalled: byPid(signalled), Alive: byPid(alive)}
	if len(alive) > 0 {
		errs = append(errs, fmt.Errorf("%w: %d processes", errTreeLives, len(alive)))
	}
	if err := errors.Join(errs...); err != nil {
		return end, fmt.Errorf("proc: ending %s: %w", p.what, err)
	}
	return end, nil
}

// firstTree is the tree start finds in a read of s.table, with each process p.missed names and each that
// read has under one, or nil with why it is refused; a tree may come with the errUnread of a read that was
// not whole. Where p.part is set, a read that was not whole and does not hold the root is made again, after
// each pause, for no longer than p.settle, which is then what is left of it.
func (s endedSteps) firstTree(start func(map[int]tabEntry) map[int]uint64, p *endPlan) (map[int]uint64, error) {
	tab, err := s.read(p.part)
	tree := start(tab)
	for due := s.now().Add(p.settle); p.part && len(tree) == 0 && errors.Is(err, errUnread) && s.now().Before(due); p.settle = due.Sub(s.now()) {
		s.pause()
		tab, err = s.read(p.part)
		tree = start(tab)
	}
	if p.missed != nil {
		maps.Copy(tree, p.missed.tree)
		tree = grown(tab, tree, s.later)
	}
	if err != nil && (!p.part || !errors.Is(err, errUnread) || len(tree) == 0) {
		return nil, fmt.Errorf("proc: reading the processes of %s: %w", p.what, err)
	}
	if len(tree) == 0 {
		return nil, errStale
	}
	if _, in := tree[p.self]; in {
		return nil, errTreeHoldsCaller
	}
	return tree, err
}

// read is table, where part is set with a read that failed whole, as with no descriptor left to list the
// processes by, an errUnread too: it missed the root, as one that was not whole may.
func (s endedSteps) read(part bool) (map[int]tabEntry, error) {
	tab, err := s.table()
	if part && err != nil && !errors.Is(err, errUnread) {
		err = fmt.Errorf("%w: %w", errUnread, err)
	}
	return tab, err
}

// ask is end, with the failed read of a process it could not read kept in unread by its pid, in place
// of an error, until an ask that reads it.
func (s endedSteps) ask(unread map[int]error, pid int, born uint64, term bool) (bool, error) {
	sent, err := s.end(pid, born, term)
	delete(unread, pid)
	if errors.Is(err, errUnread) {
		unread[pid], err = err, nil
	}
	return sent, err
}

// waitFor pauses until no process of tree is alive or deadline has passed, and runs again, which asks
// once more the processes that could not be read, after each pause.
func (s endedSteps) waitFor(tree map[int]uint64, deadline time.Time, again func()) {
	alive := func(pid int) bool {
		is, _ := s.alive(pid, tree[pid]) //nolint:errcheck // one that could not be read is alive, and look gives its error
		return is
	}
	for s.now().Before(deadline) && slices.ContainsFunc(slices.Collect(maps.Keys(tree)), alive) {
		s.pause()
		again()
	}
}

// look is each process of tree that is alive, with the failed read of each such one whose state could
// not be read now, which it adds to unread, or, by unread, could not be when it was last to be ended.
func (s endedSteps) look(tree map[int]uint64, unread map[int]error) (map[int]uint64, error) {
	alive := map[int]uint64{}
	var errs []error
	for _, pid := range slices.Sorted(maps.Keys(tree)) {
		is, err := s.alive(pid, tree[pid])
		if err != nil {
			unread[pid] = err
		}
		if is {
			alive[pid] = tree[pid]
			errs = append(errs, unread[pid])
		}
	}
	return alive, errors.Join(errs...)
}
