//go:build unix

package proc

import (
	"errors"
	"iter"
	"maps"
	"slices"
)

// withProcs runs act on the proc mount, once this system names trees and procOwn has checked it, and
// closes the mount after. A system that names no tree is its refusal, and act is not run.
func withProcs(act func(procRoot) error) error {
	if err := unnamed(treeIDHere); err != nil {
		return err
	}
	r, err := procOwn(procFS{dir: procMount})
	if err != nil {
		return err
	}
	return errors.Join(act(r), r.close())
}

// onProcs is withProcs, or the stand-in a test of the package gave the group (useProcs).
func (g *group) onProcs(act func(procRoot) error) error {
	if g.procs != nil {
		return g.procs(act)
	}
	return withProcs(act)
}

// useProcs makes procs the group's read of the proc mount, and entry its read of whether one nested
// process is alive; nil is withProcs, and processEntry. A test of the package gives a stand-in by
// Cmd's seams.
func (g *group) useProcs(procs func(func(procRoot) error) error, entry entryRead) {
	g.procs, g.entry = procs, entry
}

// useCountLag does nothing: this system has no job to count.
func (*group) useCountLag(int) {}

// snapNested reads every process descended from the leader, across process groups and sessions, by
// pid and start time (EndTree's snapshot), at the run's kill and before its first signal: a nested
// run's group, a process that called setsid, and the children of each. A parent the kill ends gives
// its children to another parent, after which no read finds them through it, so the read comes first.
// The leader aside, they are nested, and those of the run's own group, which the group's signal
// reaches, are noted. A read that fails leaves no snapshot, so the next step of the kill reads again,
// and its error is the run's; one that could not read some process (errUnread) leaves what it read,
// where that holds the leader, and its error is the run's too; a system that names no tree reads none,
// with no error. The leader is told by its pid alone, so whether that is still its own is asked once the table is read and before any of
// it is kept (ours): a no leaves an empty snapshot, and an ask that fails none. With g.mu held.
func (g *group) snapNested() {
	pid, ok := g.leaderPid()
	g.killing = true
	if g.nested != nil || !ok {
		return
	}
	if unnamed(treeIDHere) != nil {
		g.nested = map[int]uint64{}
		return
	}
	err := g.onProcs(func(r procRoot) error {
		tab, err := processTable(r)
		e, ok := tab[pid]
		if err != nil && (!ok || !errors.Is(err, errUnread)) {
			return err
		}
		if !ok {
			g.nested = map[int]uint64{}
			return nil
		}
		if err := g.ours(pid); err != nil {
			if errors.Is(err, errReaped) {
				g.nested = map[int]uint64{}
			}
			return nil // a failed ask's error is kept in askErr
		}
		g.born, g.nested, g.ownGroup = e.born, map[int]uint64{}, map[int]bool{}
		g.keepNested(tab, treeOf(tab, pid, e.born, true, false))
		return err
	})
	g.nestedErr = errors.Join(g.nestedErr, err)
}

// keepNested keeps tree, as tab read it, the leader aside, in the snapshot, noting each process of the
// run's own group. With g.mu held.
func (g *group) keepNested(tab map[int]tabEntry, tree map[int]uint64) {
	pid, _ := g.leaderPid()
	for p, b := range tree {
		if p != pid {
			g.nested[p], g.ownGroup[p] = b, tab[p].pgid == pid
		}
	}
}

// growNested reads the processes again, once a kill has fired, and adds each new child of a process
// of the snapshot or of the leader, before the group's SIGKILL, as EndTree reads again before its
// kill: a process started during the Grace, in a session of its own, by a member the group's kill
// then ends, is in it. A snapshot not yet read is read now. The leader is held to its start time here,
// so a process that took its pid gives no child, and nothing is asked. With g.mu held.
func (g *group) growNested() {
	pid, ok := g.leaderPid()
	if !g.killing || !ok {
		return
	}
	if g.nested == nil {
		g.snapNested()
		return
	}
	if len(g.nested) == 0 && g.born == 0 {
		return
	}
	err := g.onProcs(func(r procRoot) error {
		tab, err := processTable(r)
		if err != nil && !errors.Is(err, errUnread) {
			return err
		}
		tree := maps.Clone(g.nested)
		tree[pid] = g.born
		g.keepNested(tab, grown(tab, tree, false))
		return err
	})
	g.nestedErr = errors.Join(g.nestedErr, err)
}

// sendNested sends each nested process outside the run's own group SIGTERM where term is set, and
// else SIGKILL, each only while its start time reads as the snapshot gave it (EndTree's end): a
// process that took a pid since is sent nothing, and one of the group has had the group's own, or,
// where that was withheld, is sent its own here. A process gone, or out of reach (EPERM), is no error.
// One whose state could not be read is sent nothing and kept in unread, for the next send, or
// nestedLeft, to ask again, and so is each one where the mount itself could not be read. With g.mu held.
func (g *group) sendNested(term bool) {
	if len(g.nested) == 0 {
		return
	}
	asked := false
	g.unread = map[int]error{}
	err := g.onProcs(func(r procRoot) error {
		asked = true
		return g.askNested(g.steps(r), maps.Keys(g.nested), term)
	})
	g.nestedErr = errors.Join(g.nestedErr, err)
	for pid := range g.nested {
		if !asked && (g.withheld || !g.ownGroup[pid]) {
			g.unread[pid] = asUnread(pid, err)
		}
	}
}

// steps is how a nested process is asked after and signalled, below r, by the group's own signal.
func (g *group) steps(r procRoot) endedSteps {
	return unixStepsBy(r, 0, 0, false, g.signal, g.entry)
}

// askNested is sendNested's send to those of pids, nested processes, that the group's own signal does
// not reach. With g.mu held.
func (g *group) askNested(s endedSteps, pids iter.Seq[int], term bool) error {
	var errs []error
	for _, pid := range slices.Sorted(pids) {
		if g.withheld || !g.ownGroup[pid] {
			_, err := s.ask(g.unread, pid, g.nested[pid], term)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// nestedFault is how reading and signalling the nested processes went, and the first ask after the
// leader that failed: the run's error beside the group's kill, never dropped as a group already gone is.
func (g *group) nestedFault() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return errors.Join(g.askErr, g.nestedErr)
}

// nestedLeft is whether a process of tree, a snapshot whose kill has been sent, is still alive once
// endSettle has passed or none is: one the kill did not end, which Left counts. One the kill could not
// read is asked again after each pause of that wait, and killed once it reads. One that cannot be read
// at the end counts as alive, and its read's failure is the run's error (nestedFault). Where they could not
// be looked at, whether one is alive is not known: it is true, and the error is the run's
// too. A mount that only failed to close after the look leaves what the look gave.
func (g *group) nestedLeft(tree map[int]uint64) bool {
	if len(tree) == 0 {
		return false
	}
	left, looked := false, false
	err := g.onProcs(func(r procRoot) error {
		s := g.steps(r)
		s.waitFor(tree, s.now().Add(endSettle), func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.nestedErr = errors.Join(g.nestedErr, g.askNested(s, maps.Keys(g.unread), false))
		})
		g.mu.Lock()
		defer g.mu.Unlock()
		alive, err := s.look(tree, g.unread)
		g.nestedErr = errors.Join(g.nestedErr, err)
		left, looked = len(alive) > 0, true
		return nil
	})
	if looked {
		return left
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.nestedErr = errors.Join(g.nestedErr, err)
	return true
}
