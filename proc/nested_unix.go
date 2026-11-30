//go:build unix

package proc

import (
	"errors"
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

// snapNested reads, once, at the run's kill and before its first signal, every process descended
// from the leader, across process groups and sessions, by pid and start time (EndTree's snapshot):
// a nested run's group, a process that called setsid, and the children of each. A parent the kill
// ends gives its children to another parent, after which no read finds them through it, so the read
// comes first. The leader aside, they are nested, which the kill signals beside the group. A system
// that cannot read its processes snapshots none, and its error is the kill's. With g.mu held.
func (g *group) snapNested() {
	pid, ok := g.leaderPid()
	if g.nested != nil || !ok {
		return
	}
	g.nested = map[int]uint64{}
	err := withProcs(func(r procRoot) error {
		tab, err := processTable(r)
		if err != nil {
			return err
		}
		e, ok := tab[pid]
		if !ok {
			return nil
		}
		for p, b := range treeOf(tab, pid, e.born, true, false) {
			if p != pid {
				g.nested[p] = b
			}
		}
		return nil
	})
	if !errors.Is(err, errors.ErrUnsupported) {
		g.nestedErr = errors.Join(g.nestedErr, err)
	}
}

// endNested sends each nested process SIGTERM where term is set, and else SIGKILL, each only while
// its start time reads as the snapshot gave it (EndTree's end): a process that took a pid since is
// sent nothing. Before a SIGKILL the processes are read again and each new child of a nested one is
// added. A process gone, or out of reach (EPERM), is no error. With g.mu held.
func (g *group) endNested(term bool) {
	if len(g.nested) == 0 {
		return
	}
	err := withProcs(func(r procRoot) error {
		s := unixSteps(r, 0, 0, false)
		if !term {
			if tab, err := s.table(); err == nil {
				g.nested = grown(tab, g.nested, false)
			}
		}
		var errs []error
		for _, pid := range slices.Sorted(maps.Keys(g.nested)) {
			_, err := s.end(pid, g.nested[pid], term)
			errs = append(errs, err)
		}
		return errors.Join(errs...)
	})
	g.nestedErr = errors.Join(g.nestedErr, err)
}

// nestedLeft is whether a process of tree, a snapshot endNested has killed, is still alive once
// endSettle has passed or none is: one the kill did not end, which Left counts.
func nestedLeft(tree map[int]uint64) bool {
	if len(tree) == 0 {
		return false
	}
	left := false
	_ = withProcs(func(r procRoot) error { //nolint:errcheck // a mount that cannot be read leaves left false: the kill's own error says so
		s := unixSteps(r, 0, 0, false)
		s.waitFor(tree, s.now().Add(endSettle))
		left = slices.ContainsFunc(slices.Collect(maps.Keys(tree)), func(p int) bool { return s.alive(p, tree[p]) })
		return nil
	})
	return left
}
