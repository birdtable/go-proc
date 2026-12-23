//go:build unix

package proc

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: this process's group is read by getpgid, which syscall does not give on every Unix (solaris, illumos, aix)
)

// endTree is EndTree here: pid's start time and group are read below the checked proc mount, and the
// group pid leads is signalled too when it is not this process's own.
func endTree(pid int, grace time.Duration) (TreeEnd, error) {
	if pid < 2 || pid == os.Getpid() || grace < 0 {
		return TreeEnd{}, errEndRoot
	}
	return onProcs(func(r procRoot) (TreeEnd, error) {
		pgid, born, err := leader(r, pid)
		switch {
		case errors.Is(err, errNoProcess):
			return TreeEnd{}, errStale
		case err != nil:
			return TreeEnd{}, fmt.Errorf("proc: reading process %d: %w", pid, err)
		}
		return endFrom(r, pid, born, pgid == pid, grace)
	})
}

// endTreeID is EndTreeID here: the leader id names, under Stop's guard, and its group.
func endTreeID(id TreeID, grace time.Duration) (TreeEnd, error) {
	if grace < 0 {
		return TreeEnd{}, errEndRoot
	}
	return onProcs(func(r procRoot) (TreeEnd, error) {
		here, err := place(r)
		if err != nil {
			return TreeEnd{}, err
		}
		pid, _, err := guarded(id, r, here)
		if err != nil {
			return TreeEnd{}, err
		}
		_, born, _, _ := parseTreeID(id)
		return endFrom(r, pid, born, true, grace)
	})
}

// onProcs runs act on the proc mount by withProcs, and gives act's TreeEnd.
func onProcs(act func(procRoot) (TreeEnd, error)) (TreeEnd, error) {
	var end TreeEnd
	err := withProcs(func(r procRoot) (actErr error) {
		end, actErr = act(r)
		return actErr
	})
	return end, err
}

// endFrom ends the tree under root, born at born, and, where group is set and root's group is not
// this process's, that group. This process's group is read by getpgid(0), which every Unix gives; one
// that cannot be read signals no group, as it may be this process's.
func endFrom(r procRoot, root int, born uint64, group bool, grace time.Duration) (TreeEnd, error) {
	own, err := unix.Getpgid(0)
	group = group && err == nil && root != own
	s := unixSteps(r, root, born, group)
	return endAll(s, func(tab map[int]tabEntry) map[int]uint64 { return treeOf(tab, root, born, group, false) },
		endPlan{what: fmt.Sprintf("the tree under %d", root), term: true, self: os.Getpid(), grace: grace, settle: endSettle})
}

// unixSteps is how the ending's steps are done here, below r: each signal by signalPid, to a process
// only once its start time reads as the tree's read gave it, and to root's group, where group is
// set, only while root leads it with the start time born. A process that answers ESRCH has gone, and
// one that answers EPERM runs as another user and is out of reach: neither is an error, and the
// second is in Alive after the kill. One whose start time could not be read, but for a process that
// has gone (errNoProcess), is alive, sent nothing, and an errUnread.
func unixSteps(r procRoot, root int, born uint64, group bool) endedSteps {
	return unixStepsBy(r, root, born, group, syscall.Kill, nil)
}

// unixStepsBy is unixSteps with each signal sent by kill, syscall.Kill but in a test of the package,
// and whether one process is alive read by read, processEntry where it is nil, as it is but in such a test.
func unixStepsBy(r procRoot, root int, born uint64, group bool, kill func(int, syscall.Signal) error, read entryRead) endedSteps {
	if read == nil {
		read = processEntry
	}
	sig := func(term bool) syscall.Signal {
		if term {
			return syscall.SIGTERM
		}
		return syscall.SIGKILL
	}
	sent := func(err error) (bool, error) {
		return sentBy(err, errors.Is(err, syscall.ESRCH) || errors.Is(err, syscall.EPERM))
	}
	s := endedSteps{
		table: func() (map[int]tabEntry, error) { return processTable(r) },
		alive: func(pid int, b uint64) (bool, error) {
			e, err := read(r, pid)
			switch {
			case errors.Is(err, errNoProcess):
				return false, nil
			case err != nil:
				return true, asUnread(pid, err)
			}
			return e.born == b && !e.dead, nil
		},
		whole: runCgroupsEnder(r),
		pause: func() { time.Sleep(killPause) },
		now:   time.Now,
	}
	s.end = func(pid int, b uint64, term bool) (bool, error) {
		if is, err := s.alive(pid, b); !is || err != nil {
			return false, err
		}
		return sent(signalPid(kill, pid, sig(term)))
	}
	if group {
		s.group = func(term bool) error {
			if pgid, now, err := leader(r, root); err != nil || now != born || pgid != root {
				return nil
			}
			_, err := sent(signalPid(kill, -root, sig(term)))
			return err
		}
	}
	return s
}
