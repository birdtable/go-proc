package proc

import (
	"fmt"
	"path/filepath"
)

// errNotAbsolute is a Replace whose path is a name or a relative path.
var errNotAbsolute = fmt.Errorf("%w: Replace's path is not absolute, and Replace looks nothing up: OnPath finds a program by its name", ErrRefused)

// Replace makes this process the program at path, with args after the program's name, which is path,
// and environ its whole environment: the exec of Unix, with no child and no wait. It returns only when
// that failed, and then this process goes on as it was, a umask it narrowed still narrowed, but for its
// soft limit of open files, which is back at what the process was started with.
//
// path is absolute and is never looked up: OnPath finds a program by its name first. A nil environ is
// Bare(), not this process's own environment. Of two variables of one name the last is given, as Run
// gives it, so HomeEnv and TempEnv may be appended.
//
// An empty or a relative path, and a NUL in path, args or environ, is refused with ErrRefused. A
// program that is missing, or is none, matches ErrNotStarted, by the errnos named there; every other
// errno, as EPERM and E2BIG, matches ErrRefused alone. On a system that is no Unix it is refused, with an error
// that matches ErrNotHeld and errors.ErrUnsupported: it never starts a child in the program's place.
//
// Nothing of this program runs after it: no deferred call, no flush, and every goroutine ends where it
// is. So close and flush what has to be written first.
//
// The new program keeps this process's pid, parent, process group, session, terminal, folder and umask,
// so a Run, a Foreground or a sandbox's RunHolding that started this process goes on holding it. It
// keeps too:
//   - the signals this process ignores, which stay ignored, and the signal mask of the thread; a signal
//     this process catches is back at its default;
//   - every descriptor not marked to close at exec. What package os and package net open is marked, and
//     this call waits for one whose making and marking are done under syscall.ForkLock. On macOS a
//     connection package net accepts, and a descriptor its ReadMsgUnix receives, is marked just after
//     it is made and under no lock, so one that comes at the moment of the exec can reach the program:
//     stop accepting and receiving before the call. A raw dup, and one accepted or received by a raw
//     call that asks for no mark, is not marked at all: mark it yourself;
//   - this process's children, which the new program does not know and does not reap. A tree this
//     process holds by EndWithParent ends at the exec, as at this process's end.
//
// Where this process was itself started with EndWithParent, Linux clears its parent death signal if the
// new program is set-user-id or set-group-id or has file capabilities; the run's reaper still holds it.
//
// On macOS, call it with no child about to exit: a SIGCHLD that is pending at the exec can end the new
// program at its first instruction with SIGILL, as 12 of 30,000 starts did under load, each right after
// a child's exit. A process that has started nothing does not meet it.
func Replace(path string, args, environ []string) error {
	switch {
	case path == "":
		return errEmptyPath
	case !filepath.IsAbs(path):
		return errNotAbsolute
	}
	if err := (Cmd{Path: path, Args: args, Env: environ}).nulRefused(); err != nil {
		return err
	}
	if environ == nil {
		environ = Bare()
	}
	return replace(path, args, environ)
}
