//go:build windows

package proc

import (
	"slices"
	"time"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a job is read by its handle, whose type is x/sys's
)

// emptyPause is how long emptiedBy waits between two reads of a job's count, and unended between two
// asks of a process, as long as Unix's kill waits between two tries (killPause).
const emptyPause = time.Millisecond

// emptiedBy waits, once a job was ended, until live, its count of active processes, gives none, or
// until deadline: TerminateJobObject starts each process's end and does not wait for it, so a process
// may run on for a moment after the call returned. It reads the count and nothing else, opens no
// process and ends none. A count that cannot be read ends the wait as the deadline does: what the job
// still holds is for the caller to read, or to leave.
func emptiedBy(live func() (int, error), deadline time.Time) {
	for ; ; time.Sleep(emptyPause) {
		if n, err := live(); err != nil || n <= 0 || !time.Now().Before(deadline) {
			return
		}
	}
}

// liveOf reads job's count of active processes, as emptiedBy asks for it.
func liveOf(job windows.Handle) func() (int, error) {
	return func() (int, error) {
		u, err := accounted(job)
		return u.Live, err
	}
}

// keptProcess is a process of a job, opened before the job was ended: its handle is signalled once
// it has ended, and its pid names it alone while the handle is open.
type keptProcess struct {
	pid int
	h   windows.Handle
}

// keepEach is kept and each process of pids that is not in it, opened to be waited for and queried,
// with no right to end it. A pid may have passed to another process since the job was listed, so a
// handle is kept only where Windows says that job holds its process. One that cannot be opened, or
// asked about, is not kept.
func keepEach(job windows.Handle, pids []int, kept []keptProcess) []keptProcess {
	for _, pid := range pids {
		if slices.ContainsFunc(kept, func(k keptProcess) bool { return k.pid == pid }) {
			continue
		}
		h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)) //nolint:gosec // G115: a pid Windows listed, far below 2^32
		if err != nil {
			continue
		}
		if _, err := jobHolds(job, h); err != nil {
			_ = windows.CloseHandle(h) //nolint:errcheck // a handle only asked about
			continue
		}
		kept = append(kept, keptProcess{pid: pid, h: h})
	}
	return kept
}

// unended waits until over says each of kept has ended, or until deadline, and gives each that had
// not by then, as Result.Held names it. Each is asked by itself, and once at least: one call of
// WaitForMultipleObjects takes maxWaitObjects handles, and a tree may be larger.
func unended(kept []keptProcess, over func(windows.Handle) bool, deadline time.Time) []HeldProcess {
	var held []HeldProcess
	for _, k := range kept[:min(len(kept), maxWaitObjects)] {
		for !over(k.h) {
			if !time.Now().Before(deadline) {
				held = append(held, HeldProcess{Pid: k.pid, Why: HeldNotEnded})
				break
			}
			time.Sleep(emptyPause)
		}
	}
	return held
}
