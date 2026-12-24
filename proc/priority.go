package proc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// Priority is the scheduling priority a run's program starts at. Every process the program starts
// inherits its parent's, so the whole tree runs at it, unless a process of it sets its own.
type Priority int

const (
	// PriorityNormal is the caller's own priority, as a run had before Priority: the zero value.
	PriorityNormal Priority = iota
	// PriorityLow is below the caller's, for a run that may wait for the caller and the rest of the
	// system. On Unix the program's nice is the caller's plus 10, at most 19; on Windows its priority
	// class is BELOW_NORMAL_PRIORITY_CLASS, or IDLE_PRIORITY_CLASS for an idle caller, whom below
	// normal would pass. A start is never raised above its caller, and one at the lowest already, a
	// nice of 19 or idle, stays there. The program runs no instruction at a priority above the one
	// it is given. On Linux the thread that starts it lowers its own nice before the start and ends
	// after it, so nothing else ever runs at the lowered nice; on Windows the class is given as the
	// program is made, suspended. On macOS, where nice is the whole process's, the program starts
	// through the caller's own binary, as Disclaim's does: that helper lowers its own nice and then
	// becomes the program by posix_spawn with POSIX_SPAWN_SETEXEC, keeping its pid, so the program
	// is the path and argv the Cmd gives. A helper that cannot lower its nice starts nothing, and Run
	// returns an error that wraps ErrRefused and ErrNotHeld. One that cannot start the program gives
	// an error that wraps ErrRefused and the system's error, so fs.ErrNotExist matches, and not
	// ErrNotHeld: ErrNotHeld is the refused priority, and ErrRefused alone is not, so a caller that
	// runs again at PriorityNormal asks for ErrNotHeld. Neither is given as the program's exit. Every
	// other system refuses PriorityLow with an error that wraps ErrRefused and ErrNotHeld, as its
	// nice is the whole process's, and a start lowered there would lower the caller.
	//
	// A priority is how the scheduler weighs the tree against other processes, not a limit. On Linux
	// with the scheduler's autogroup on, as most distributions ship, nice weighs only among the
	// processes of one session. A run without Terminal leads a session of its own, so there its tree
	// is weighed against each other session as one group, whatever its nice; a run with Terminal is
	// in the caller's session, where its nice weighs against the caller's. getpriority reads the
	// lowered nice either way.
	//
	// What the macOS helper asks of the caller and costs: as for Disclaim, the caller's own binary
	// must be one this package's init runs in, which any program that imports proc is, and it must
	// still be at the path os.Executable gives, where a file replaced while the caller runs is
	// started as Disclaim says; a caller whose effective ids are not its real ones,
	// as a set-user-id or set-group-id binary's, or whose binary's file carries either bit, as one
	// that has dropped to its real ids does, is refused with ErrNotHeld before anything starts.
	// Each start is one more exec, of the caller's binary, whose Go runtime starts before the helper
	// becomes the program, and two pipes: one the helper reads the program's environment from, so
	// that no environment is in an argv another local user can read by ps, and one it reports
	// on that it is about to become the program, or why it could not.
	PriorityLow
	// PriorityReset is the system's ordinary priority, whatever the caller's, for Detached.Priority
	// alone: a Cmd and a Fore refuse it. It is for a caller that runs low and starts the work itself.
	// On Windows the leader is made in NORMAL_PRIORITY_CLASS, and its class is read before its first
	// instruction: where a job the caller is in holds its processes to another, Start starts nothing,
	// with an error that wraps ErrRefused and ErrNotHeld.
	// On Unix the ordinary nice is 0, and an unprivileged process may not lower its own, so it holds
	// only where the caller's nice is 0 already: from any other, or one that cannot be read, Start
	// starts nothing, with an error that wraps ErrRefused and ErrNotHeld, and a caller that takes its
	// own priority instead asks again with PriorityNormal.
	PriorityReset
)

var (
	errPriority         = fmt.Errorf("%w: Priority is none of PriorityNormal and PriorityLow", ErrRefused)
	errDetachedPriority = fmt.Errorf("%w: Detached.Priority is none of PriorityNormal and PriorityReset", ErrRefused)
	errNoReset          = notHeld{fmt.Errorf("%w: PriorityReset starts a tree at nice 0 only from a caller at nice 0, since a process may not lower its own nice, so nothing was started: %w", ErrRefused, errors.ErrUnsupported)}
	errNoPriority       = notHeld{fmt.Errorf("%w: PriorityLow lowers the program's nice, which this system keeps for the whole process, so the start would lower the caller too: %w", ErrRefused, errors.ErrUnsupported)}
	errLowSelf          = fmt.Errorf("%w: PriorityLow starts the program here through this process's own binary, whose path or file is unknown", ErrRefused)
	errLowSetID         = notHeld{fmt.Errorf("%w: PriorityLow starts the program here through this process's own binary, whose shim starts nothing where the effective ids are not the real ones, as they are here or as its set-user-id or set-group-id file would make them: %w", ErrRefused, errors.ErrUnsupported)}
)

// priorityRefused is why a run or a Fore at p is not started here, or nil: a value that is none of
// the package's, PriorityLow on a system whose nice is the whole process's, and where the start goes
// through this binary (lowBySelf), PriorityLow where its path or file is unknown, or its ids or its
// file's are set (lowSelfRefused).
func priorityRefused(p Priority) error {
	switch {
	case p < PriorityNormal || p > PriorityLow:
		return errPriority
	case p == PriorityNormal:
		return nil
	case !lowHere:
		return errNoPriority
	}
	if lowBySelf {
		var mode fs.FileMode
		exe, err := os.Executable()
		if err == nil {
			var info fs.FileInfo
			if info, err = os.Stat(exe); err == nil {
				mode = info.Mode()
			}
		}
		return lowSelfRefused(err, idsSet(), mode)
	}
	return nil
}

// lowSelfRefused is why a PriorityLow start through this binary is refused, or nil: where exeErr,
// its path or its file is unknown, and where setID, this process's effective ids are not its real
// ones, or mode, its file's, is set-user-id or set-group-id, so the shim, an exec of that file,
// would run with ids not its real ones wherever the file's owner is not the caller, and start
// nothing (disclaimShim): the start is refused here before anything runs.
func lowSelfRefused(exeErr error, setID bool, mode fs.FileMode) error {
	switch {
	case exeErr != nil:
		return fmt.Errorf("%w: %w", errLowSelf, exeErr)
	case setID || mode&(fs.ModeSetuid|fs.ModeSetgid) != 0:
		return errLowSetID
	}
	return nil
}

// resetFrom is why a PriorityReset start by a caller whose nice was read as nice, or not, by err, is
// refused, or nil.
func resetFrom(nice int, err error) error {
	switch {
	case err != nil:
		return fmt.Errorf("%w: the caller's nice could not be read: %w", errNoReset, err)
	case nice != 0:
		return fmt.Errorf("%w: the caller's nice is %d", errNoReset, nice)
	}
	return nil
}

// startCheck is the check of a start startAt made: nil once the program has started, or why it has
// not. Where a shim reports that, the check waits for the report until done is closed; nil never is.
type startCheck func(done <-chan struct{}) error

// noReport is the check of a start that has no shim to report (startAt): none.
func noReport(<-chan struct{}) error { return nil }

// lowNice is the nice a PriorityLow start gives the program whose caller's nice is nice: ten more,
// at most 19, the lowest a nice goes.
func lowNice(nice int) int { return min(nice+10, 19) }
