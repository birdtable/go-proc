package proc

import (
	"errors"
	"fmt"
	"runtime"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: a thread's own nice is read and set by getpriority and setpriority on its thread id, in x/sys alone
)

// lowHere is whether this system starts a PriorityLow run, and lowBySelf whether it does so through
// this binary: Linux starts one from a thread of its own, lowered.
const (
	lowHere   = true
	lowBySelf = false
)

// errLowNiceBase is a start whose thread could not read or lower its nice, so nothing was started,
// built at init; errLowNice adds the cause.
var errLowNiceBase = notHeld{fmt.Errorf("%w: the thread that starts a PriorityLow run could not lower its nice, so nothing was started: %w", ErrRefused, errors.ErrUnsupported)}

// errLowNice is errLowNiceBase with its cause, err.
func errLowNice(err error) error {
	return fmt.Errorf("%w: %w", errLowNiceBase, err)
}

// startAt runs start, the fork and exec of cmd, at p. For PriorityLow it runs on a goroutine locked
// to its thread, which lowers its own nice (lowNice of its own) before it, as Linux keeps a nice per
// thread and a child is born with its parent thread's: so the program, and with it every process of
// its tree, is lowered before its first instruction, and no other thread of the caller is. The
// goroutine ends still locked, so Go ends the thread with it, and nothing else ever runs at that
// nice: Go starts no thread from a locked one, but through a thread of its own, so none inherits it.
func startAt(_ *process, p Priority, _ []string, start func() error) (func() error, error) {
	if p != PriorityLow {
		return noReport, start()
	}
	done := make(chan error, 1)
	go func() {
		// No UnlockOSThread: see above.
		runtime.LockOSThread()
		done <- lowered(unix.Gettid(), unix.Getpriority, unix.Setpriority, start)
	}()
	return noReport, <-done
}

// lowered sets thread tid's nice to lowNice of its own by get and set, then runs start: an error of
// either is the start's, and nothing is started. get gives what the getpriority call gives on Linux,
// 20 less the nice, so 1 to 40.
func lowered(tid int, get func(which, who int) (int, error), set func(which, who, prio int) error, start func() error) error {
	raw, err := get(unix.PRIO_PROCESS, tid)
	if err != nil {
		return errLowNice(err)
	}
	if err := set(unix.PRIO_PROCESS, tid, lowNice(20-raw)); err != nil {
		return errLowNice(err)
	}
	return start()
}

// ownNice is the nice of the thread that calls it, which a child it forks is born with: the
// getpriority call gives 20 less the nice on Linux.
func ownNice() (int, error) {
	raw, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
	return 20 - raw, err //nolint:wrapcheck // resetFrom wraps it, and names the read
}

// idsSet is false: only macOS starts a PriorityLow run through its own binary (lowBySelf), whose
// shim reads its ids.
func idsSet() bool { return false }

// ignoredWord is empty: no shim starts a program here (disclaimed).
func ignoredWord() string { return "" }
