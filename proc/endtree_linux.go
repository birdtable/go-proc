//go:build linux

package proc

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the ending reads /proc below one descriptor by openat2, as the guard does
)

// processEntry reads the parent, group, start time and state of process pid from <pid>/stat below r.
// A dead task (X) has exited, and so has a zombie (Z) whose task folder holds no thread but itself: a
// leader that exited its thread alone (pthread_exit) reads Z while its other threads run on, and is
// not dead. A pid no process has is errNoProcess.
func processEntry(r procRoot, pid int) (tabEntry, error) {
	f, err := stat(r, pid)
	if err != nil {
		return tabEntry{}, err
	}
	ppid, errP := strconv.Atoi(f[1])
	pgid, errG := strconv.Atoi(f[2])
	born, errB := strconv.ParseUint(f[19], 10, 64)
	if err := errors.Join(errP, errG, errB); err != nil {
		return tabEntry{}, fmt.Errorf("the stat of process %d: %w", pid, err)
	}
	e := tabEntry{ppid: ppid, pgid: pgid, born: born, dead: f[0] == "X"}
	if f[0] == "Z" {
		on, err := threadsOn(r, pid)
		if err != nil {
			return tabEntry{}, fmt.Errorf("the threads of process %d: %w", pid, err)
		}
		e.dead = !on
	}
	return e, nil
}

// threadsOn is whether process pid's task folder below r holds a thread other than its leader. One
// that has gone holds none.
func threadsOn(r procRoot, pid int) (bool, error) {
	names, err := r.names(strconv.Itoa(pid) + "/task")
	if err != nil {
		if readGone(err) {
			return false, nil
		}
		return false, err
	}
	return slices.ContainsFunc(names, func(n string) bool { return n != strconv.Itoa(pid) }), nil
}

// processTable reads every process pidsBelow lists below r, and its stat. A process that ends
// between the listing and its stat, or whose stat this process may not read, as one of another user
// under hidepid, is left out: it is gone, or out of a signal's reach. One whose stat could not be read
// for another reason is left out too, and the read of the others comes with the first such one's
// errUnread and their count.
func processTable(r procRoot) (map[int]tabEntry, error) {
	pids, err := pidsBelow(r)
	if err != nil {
		return nil, err
	}
	tab := make(map[int]tabEntry, len(pids))
	var first error
	unread := 0
	for _, pid := range pids {
		e, err := processEntry(r, pid)
		switch {
		case err == nil:
			tab[pid] = e
		case errors.Is(err, errNoProcess) || errors.Is(err, os.ErrPermission):
		default:
			first = cmp.Or(first, asUnread(pid, err))
			unread++
		}
	}
	if first != nil {
		return tab, fmt.Errorf("%d of %d processes: %w", unread, len(pids), first)
	}
	return tab, nil
}

// runCgroupsEnder is the ending's whole here: each run cgroup, one proc made and named (runName), that
// a process of the tree is in, read from <pid>/cgroup below r while the process still has its start
// time, is ended by cgroup.kill. A run's cgroup holds that run's tree alone, so its kill reaches a
// process of it that left the tree by a double fork. One this process is in, or below, is left alone,
// and so is every cgroup where the cgroup v2 mount is not one.
func runCgroupsEnder(r procRoot) func(map[int]uint64) error {
	return func(tree map[int]uint64) error {
		if m, err := (sysCgroups{}).magic(cgroupMount); err != nil || m != unix.CGROUP2_SUPER_MAGIC {
			return nil
		}
		b, err := r.read(r.fd, "self/cgroup")
		own, ok := ownCgroup(b)
		if err != nil || !ok {
			return nil
		}
		var errs []error
		ended := map[string]bool{}
		for pid, born := range tree {
			b, err := r.read(r.fd, strconv.Itoa(pid)+"/cgroup")
			p, ok := ownCgroup(b)
			if err != nil || !ok || ended[p] || !endsWhole(own, p) {
				continue
			}
			if e, err := processEntry(r, pid); err != nil || e.born != born {
				continue
			}
			ended[p] = true
			if err := (sysCgroups{}).write(filepath.Join(cgroupMount, p, "cgroup.kill"), "1"); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, fmt.Errorf("ending the run cgroup of process %d: %w", pid, err))
			}
		}
		return errors.Join(errs...)
	}
}

// endsWhole is whether the ending may end the cgroup p whole, from a process in the cgroup own: p is a
// run's own, by its name, and neither own nor a cgroup own is below.
func endsWhole(own, p string) bool {
	return inRun(filepath.Base(p)) && own != p && !strings.HasPrefix(own, p+"/")
}
