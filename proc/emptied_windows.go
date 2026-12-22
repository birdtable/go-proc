//go:build windows

package proc

import (
	"time"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a job is read by its handle, whose type is x/sys's
)

// emptyPause is how long emptied waits between two reads of a job's count, as long as Unix's kill
// waits between two tries (killPause).
const emptyPause = time.Millisecond

// emptied waits, once a job was ended, until live, its count of active processes, gives none, for up
// to endSettle, as long as Unix's kills of a group go on: TerminateJobObject starts each process's
// end and does not wait for it, so a process may run on for a moment after the call returned. It
// reads the count and nothing else, opens no process and ends none. A count that cannot be read ends
// the wait as the bound does: what the job still holds is for the caller to read, or to leave.
func emptied(live func() (int, error)) { emptiedBy(live, time.Now().Add(endSettle)) }

// emptiedBy is emptied with deadline the end of its wait, for a caller whose waits share one.
func emptiedBy(live func() (int, error), deadline time.Time) {
	for ; ; time.Sleep(emptyPause) {
		if n, err := live(); err != nil || n <= 0 || !time.Now().Before(deadline) {
			return
		}
	}
}

// liveOf reads job's count of active processes, as emptied asks for it.
func liveOf(job windows.Handle) func() (int, error) {
	return func() (int, error) {
		u, err := accounted(job)
		return u.Live, err
	}
}
