package proc

import (
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a process is read and ended by its handle, which the calls of x/sys alone open
)

// endAccess is what the ending opens a process with: its creation time and exit code, and the right
// to end it.
const endAccess = windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.PROCESS_TERMINATE

// endTree is EndTree here: pid's creation time is read, and each process of its tree is ended by
// TerminateProcess. There is no group, and grace is not waited: no signal a program with no console
// can catch reaches it.
func endTree(pid int, grace time.Duration) (TreeEnd, error) {
	if pid < 2 || pid == os.Getpid() || grace < 0 {
		return TreeEnd{}, errEndRoot
	}
	born, _, err := createdAt(pid)
	if err != nil {
		return TreeEnd{}, errStale
	}
	return endAll(windowsSteps(0), func(tab map[int]tabEntry) map[int]uint64 { return treeOf(tab, pid, born, false, true) },
		endPlan{what: fmt.Sprintf("the tree under %d", pid), self: os.Getpid(), settle: endSettle})
}

// endTreeID is EndTreeID here: the tree's job, checked and opened as Stop opens it, its processes read and
// ended with it, and each process descended from one of them ended by TerminateProcess.
func endTreeID(id TreeID, grace time.Duration) (TreeEnd, error) {
	if grace < 0 {
		return TreeEnd{}, errEndRoot
	}
	return endJobTree(id, endSettle, hasEnded)
}

// endJobTree is endTreeID with settle how long the killed processes are waited for, and ended whether
// the process a handle names has ended, hasEnded outside a test. A settle of 0 shortens the wait
// alone: the kill is sent, and Alive is read after it, all the same.
func endJobTree(id TreeID, settle time.Duration, ended func(windows.Handle) bool) (TreeEnd, error) {
	return inJob(id, thisSession, jobQuery|jobTerminate, "ending", func(job windows.Handle) (TreeEnd, error) {
		pids, err := listed(job)
		if err != nil {
			return TreeEnd{}, err
		}
		start := func(tab map[int]tabEntry) map[int]uint64 {
			tree := map[int]uint64{}
			for _, pid := range pids {
				if e, ok := tab[pid]; ok {
					tree[pid] = e.born
				}
			}
			return grown(tab, tree, true)
		}
		s := windowsSteps(job)
		s.alive = func(pid int, born uint64) (bool, error) { return runsOn(pid, born, ended), nil }
		return endAll(s, start, endPlan{what: fmt.Sprintf("tree %s", id), self: os.Getpid(), settle: settle})
	})
}

// windowsSteps is how the ending's steps are done here: each process ended by its own handle, opened
// by its pid, once its creation time reads as the tree's read gave it, and job, where there is one,
// ended whole. A process this process may not open, as one of another user or a protected one, is
// out of reach: it is no error, and is in Alive after the kill. A process is alive until it has
// ended (runsOn), so one that was exiting already is sent nothing and is waited for all the same.
func windowsSteps(job windows.Handle) endedSteps {
	s := endedSteps{
		table: func() (map[int]tabEntry, error) { return processTable(procRoot{}) },
		alive: func(pid int, born uint64) (bool, error) { return runsOn(pid, born, hasEnded), nil },
		end: func(pid int, born uint64, _ bool) (ended bool, err error) {
			h, err := windows.OpenProcess(endAccess, false, uint32(pid)) //nolint:gosec // G115: a pid Windows listed, far below 2^32
			if err != nil {
				return false, nil
			}
			defer func() { err = errors.Join(err, windows.CloseHandle(h)) }()
			return endOpened(h, born, windows.TerminateProcess)
		},
		pause: func() { time.Sleep(time.Millisecond) },
		now:   time.Now,
		later: true,
	}
	if job != 0 {
		s.group = func(bool) error { return windows.TerminateJobObject(job, 1) }
	}
	return s
}

// endOpened ends the process h names by terminate while it was created at born and is not exiting.
func endOpened(h windows.Handle, born uint64, terminate func(windows.Handle, uint32) error) (bool, error) {
	if b, err := creation(h); err != nil || b != born || exiting(h) {
		return false, nil
	}
	err := terminate(h, 1)
	return sentBy(err, errors.Is(err, windows.ERROR_ACCESS_DENIED))
}

// runsOn is whether process pid, created at born, has not ended, as ended reads its handle. Its exit
// code is set as its exit begins, while it may still hold its files and its place in a job, so the
// code does not say so. A process that may be read but not waited for is alive until its exit begins,
// as createdAt reads it.
func runsOn(pid int, born uint64, ended func(windows.Handle) bool) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)) //nolint:gosec // G115: a pid Windows listed, far below 2^32
	if err != nil {
		b, live, err := createdAt(pid)
		return err == nil && b == born && live
	}
	defer func() { _ = windows.CloseHandle(h) }() //nolint:errcheck // a handle opened here to read by, whose close changes no answer
	b, err := creation(h)
	return err == nil && b == born && !ended(h)
}

// createdAt is process pid's creation time and whether it has not begun to exit.
func createdAt(pid int) (born uint64, live bool, err error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)) //nolint:gosec // G115: a pid Windows listed, far below 2^32
	if err != nil {
		return 0, false, err
	}
	defer func() { err = errors.Join(err, windows.CloseHandle(h)) }()
	born, err = creation(h)
	return born, !exiting(h), err
}

// creation is the creation time of the process h names, in 100 ns intervals from 1601.
func creation(h windows.Handle) (uint64, error) {
	var c, e, k, u windows.Filetime
	if err := windows.GetProcessTimes(h, &c, &e, &k, &u); err != nil {
		return 0, err
	}
	return uint64(filetimeCount(c)), nil //nolint:gosec // G115: a creation time after 1601
}

// processTable reads every process eachProcess walks, each with its parent and its creation time,
// and no parent where the parent's pid names a newer process (reusedParents). One this process may
// not open has no creation time to read, and is left out.
func processTable(procRoot) (map[int]tabEntry, error) {
	tab := map[int]tabEntry{}
	err := eachProcess(func(pe *windows.ProcessEntry32) {
		pid := int(pe.ProcessID)
		if born, live, err := createdAt(pid); err == nil {
			tab[pid] = tabEntry{ppid: int(pe.ParentProcessID), born: born, dead: !live}
		}
	})
	return reusedParents(tab), err
}
