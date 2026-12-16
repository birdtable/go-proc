// Package awake keeps the machine from sleeping while a process runs: Hold holds the system's own
// sleep hold for the life of a pid, and ends it when that process ends, when the caller releases it
// or when the caller's ctx ends, whichever comes first.
//
// Each system holds it its own way, and each blocks the machine's idle sleep only: a lid closed, or
// a sleep the user asks for, still sleeps.
//   - macOS: /usr/bin/caffeinate -i -w <pid>, run through proc, an assertion that prevents idle
//     system sleep, which caffeinate drops when the pid ends. It shows in pmset -g assertions.
//   - Linux: /usr/bin/systemd-inhibit --what=sleep:idle --mode=block, run through proc, holding
//     logind's lock while /usr/bin/tail --pid=<pid> waits for the pid. It shows in
//     systemd-inhibit --list. A system without systemd as its init, or without either program, has
//     no way here, and Hold refuses with errors.ErrUnsupported. logind may refuse the lock too, as
//     polkit does by default to an account with no active local logind session: a CI runner, an
//     ssh login with no seat, or a user unit outside a session. Hold then refuses with
//     errors.ErrUnsupported, wrapping systemd-inhibit's own message. The tail is run by /bin/sh,
//     which writes one line first, so Hold knows the lock is held.
//   - Windows: a power request, PowerCreateRequest and PowerSetRequest(PowerRequestSystemRequired),
//     with a reason naming this program and the pid, cleared when a wait on the pid's process
//     handle ends. No program runs. It shows in powercfg /requests.
//   - Any other system has no way here: Hold refuses with errors.ErrUnsupported.
//
// The helper of macOS and Linux is a child of this process, in a proc tree of its own, and ends
// with the hold: release, or ctx's end, kills its tree. On macOS and Linux it follows the pid by
// its number, as caffeinate and tail do; on Windows the hold follows the process the pid named
// when Hold opened it. A Windows power request ends with this process; a macOS or Linux helper
// outlives it, until the pid ends. OutlivesCaller says which, for the system the program is built
// for.
//
// Paths are fixed: no helper is looked up in PATH.
package awake

import (
	"context"
	"fmt"
	"math"
	"sync"

	"github.com/birdtable/go-proc/proc"
)

// Hold keeps the machine from sleeping while the process pid runs. It returns at once, on Linux once
// logind holds the lock. The hold ends at the first of: the process's end, a call to release, and
// ctx's end.
//
// release ends the hold whether or not the process has ended, and waits until it has ended: on
// macOS and Linux until the helper's tree is gone. It gives nil when the hold ended as asked (the
// process's end, release, or ctx's end), and the helper's failure otherwise, as when it exited on
// its own with a code that is not 0 before the process ended. A second call gives the same.
// Call it once the hold is no longer wanted, even after ctx's end, to learn how the hold ended.
//
// A pid below 1 or above math.MaxInt32, or one no process has, is refused, wrapping
// proc.ErrNoProcess, and nothing is held. On Windows a pid whose process has exited is one no
// process has, though Windows opens it while any handle of it is open. A ctx already ended is refused with its cause. A
// system with no way to hold, or one that refuses the hold, is refused with an error wrapping
// errors.ErrUnsupported: a caller makes that one check and carries on without a hold. On Windows a
// pid of a process the caller may not open (OpenProcess' access denied) is a third case, an error
// that matches neither, and nothing is held.
//
// A caller that exits before the pid ends, without a release, reads OutlivesCaller and reports the
// machine unheld where it is false: there the hold ends with the caller. Where it is true the hold
// runs on until the pid ends.
func Hold(ctx context.Context, pid int) (release func() error, err error) {
	h, err := hold(ctx, pid, start)
	if err != nil {
		return nil, err
	}
	return h.release, nil
}

// holding is one hold: done closes once it has ended, err set before that, and end asks it to end,
// at any time and any number of times.
type holding struct {
	done chan struct{}
	err  error
	end  func()
}

// hold checks pid and ctx, starts the hold by begin, this system's start in Hold, and ends it at
// ctx's end.
func hold(ctx context.Context, pid int, begin func(context.Context, int) (*holding, error)) (*holding, error) {
	if err := checkPid(pid); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("awake: %w", context.Cause(ctx))
	}
	h, err := begin(ctx, pid)
	if err != nil {
		return nil, err
	}
	go func() {
		select {
		case <-ctx.Done():
			h.end()
		case <-h.done:
		}
	}()
	return h, nil
}

// checkPid refuses a pid below 1 or above math.MaxInt32, before any system is asked about it:
// Windows takes a pid as a uint32, which would hold 1<<32 + 4 as pid 4, the System process.
func checkPid(pid int) error {
	if pid < 1 || pid > math.MaxInt32 {
		return fmt.Errorf("awake: pid %d: %w", pid, proc.ErrNoProcess)
	}
	return nil
}

// release ends the hold, waits for its end and gives how it ended.
func (h *holding) release() error {
	h.end()
	<-h.done
	return h.err
}

// newHolding is a holding whose end is end, run once.
func newHolding(end func()) *holding {
	var once sync.Once
	return &holding{done: make(chan struct{}), end: func() { once.Do(end) }}
}
