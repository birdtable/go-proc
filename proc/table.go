package proc

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"time"
)

// ErrNoProcess is a read of a pid no process has: one that never ran, one that ended and was
// reaped, or a pid below 1, which names no process here. A process that ended and is not yet
// reaped is still read on macOS and Linux.
var ErrNoProcess = errors.New("no process has the pid")

// errNoProcess is what a read of a pid no process has gives here: the value ErrNoProcess was given.
var errNoProcess = ErrNoProcess

// clockTick is Linux's USER_HZ clock tick, the unit of a start time in /proc's stat, and Ticks'.
const clockTick = 10 * time.Millisecond

// Born is when a process started, as the system counts it, so a pid read twice is known for the
// same process or for another that took the pid after the first ended. It is a count of a unit:
// on macOS microseconds from 1970, exact; on Linux clock ticks from this boot, read with this
// boot's id and the reader's pid and time namespaces; on Windows the creation time in 100 ns from
// 1970. The zero Born is no start, as Table gives where the system will not say.
type Born struct {
	count uint64
	unit  time.Duration
	boot  int64  // Linux: this boot's start, in seconds from 1970, as /proc/stat's btime gives it
	place string // Linux: this boot's id and the reader's pid and time namespaces
}

// Time is when the process started: on macOS exact to the microsecond; on Linux the boot's start
// to the second, as btime gives it, and the clock ticks after it, so a second either way; on
// Windows to 100 ns. The zero Born's is the zero Time.
func (b Born) Time() time.Time {
	if b.unit == 0 {
		return time.Time{}
	}
	return time.Unix(b.boot, 0).Add(time.Duration(b.count) * b.unit) //nolint:gosec // G115: a count of microseconds or 100 ns from 1970, or of ticks from boot, is far below 2^63 ns
}

// Ticks is the start in clock ticks from boot, the twenty-second field of Linux's
// /proc/<pid>/stat, and true; on every other system it is 0 and false.
func (b Born) Ticks() (uint64, bool) {
	if b.unit != clockTick {
		return 0, false
	}
	return b.count, true
}

// Equal is whether b and o are one start: the same count of the same unit, and on Linux read in
// the same boot and pid and time namespaces. A zero Born is Equal to none.
func (b Born) Equal(o Born) bool {
	return b.unit != 0 && b.count == o.count && b.unit == o.unit && b.place == o.place
}

// StartOf is when process pid started. A pid no process has is ErrNoProcess; on a system that
// does not say, as FreeBSD's is not read here, it is an error that wraps errors.ErrUnsupported.
func StartOf(pid int) (Born, error) {
	if !tableHere {
		return Born{}, errNoTable
	}
	if pid < 1 {
		return Born{}, errNoProcess
	}
	return startOf(pid)
}

// Proc is one process of the Table. It holds no argument and no environment of the process, and
// nothing read from its memory: a caller lists processes with it, and learns no secret a program
// was handed.
type Proc struct {
	// PID is the process's, and PPID its parent's: on Windows the pid its parent had, which names
	// another process where that parent ended and the pid was given again, a newer one by its Born.
	PID, PPID int
	// Group is the process group: 0 on Windows, which has none.
	Group int
	// Born is when it started: the zero Born where the system will not say, as Windows does not of
	// a protected process.
	Born Born
	// Name is the base name of the file it execs, by proc_pidpath on macOS, or its first 16 bytes
	// where macOS will not give a path; on Linux its stat's comm, at most 15 bytes, which the
	// program may set; on Windows its Toolhelp entry's exe name.
	Name string
	// Resident is its resident set in bytes, where ResidentRead, and CPU its user and system time,
	// where CPURead. A figure the system will not give, as for another user's process to a caller
	// not root on macOS, or a protected one on Windows, is 0 with its Read false: read that first.
	Resident     int64
	ResidentRead bool
	CPU          time.Duration
	CPURead      bool
}

// Table is every process of the system that this one is shown, by pid, from one sample: a process
// that ends while it is read is left out, and one started meanwhile may be in it or not. One that
// ended and is not yet reaped is still in it on macOS and Linux, and nothing in its Proc says so; on
// Windows it is left out. Each is read as Proc says, never its arguments or environment, and by no
// program run. Linux reads it from /proc, below the mount procOwn checks; one mounted with hidepid
// shows another user's processes to none but root, and Table leaves out each it is not shown or whose
// stat it is refused. On a system Table does not read, it is an error that wraps errors.ErrUnsupported.
// On a loaded Mac the list has taken over a second, most likely as macOS waits in it for each process
// that is in an exec: a caller that needs only its own children has SelfAndChildren.
func Table() (map[int]Proc, error) {
	if !tableHere {
		return nil, errNoTable
	}
	return table()
}

// SelfAndChildren is this process and each of its direct children, by pid, each Proc as Table gives
// it, and no other process: no grandchild is in it. A child that ended and is not yet reaped is in it
// where Table has it, on macOS and Linux, and one gone while it is read is left out. This process not
// read is an error, never a map without it. On a system Table does not read, it is an error that wraps
// errors.ErrUnsupported.
//
// The parent is the one the system names at the read: on macOS a child that a debugger has attached to
// is the debugger's, and on Linux a process that takes in orphans, as pid 1 of a container does, has
// them as its children.
//
// On macOS it never asks for the system's whole list, as Table does: it asks for the pids of this
// process's children, then reads each. A child that runs as another user, as a set-user-id program
// does, is read by a call that can wait while that child is in an exec; no other child is. A sandbox
// that denies the list of pids makes it an error that wraps os.ErrPermission. On Linux it reads every
// process's stat, as Table does, and where /proc is mounted with hidepid a child that runs as another
// user is left out, with no error, unless this process is root. On Windows it walks the system's list,
// opens this process and its children alone, and leaves out a child whose parent or start Windows will
// not say, or whose start is before this process's: that one's parent was another process, which had
// this pid first. Start times there are the wall clock's, so a clock set back can leave out a child.
func SelfAndChildren() (map[int]Proc, error) {
	if !tableHere {
		return nil, errNoTable
	}
	self := os.Getpid()
	procs, err := tableNear(self)
	if err != nil {
		return nil, err
	}
	return familyOf(procs, self)
}

// familyOf is procs with every process taken out but self and those whose parent self is. No self in
// procs is an error.
func familyOf(procs map[int]Proc, self int) (map[int]Proc, error) {
	if _, ok := procs[self]; !ok {
		return nil, fmt.Errorf("proc: the system did not give this process, %d, in its process table", self)
	}
	maps.DeleteFunc(procs, func(pid int, p Proc) bool { return pid != self && p.PPID != self })
	return procs, nil
}

// FootprintKind names the figure Footprint gives.
type FootprintKind string

// The kinds of figure, one for each system Footprint reads.
const (
	// FootprintPhys is macOS's phys_footprint, which Activity Monitor shows as Memory.
	FootprintPhys FootprintKind = "phys-footprint"
	// FootprintPSS is Linux's proportional set size, Pss in smaps_rollup: each page shared counted
	// as its share.
	FootprintPSS FootprintKind = "pss"
	// FootprintPrivate is Windows' private working set.
	FootprintPrivate FootprintKind = "private"
)

// Footprint is process pid's memory, in bytes, by the figure Sampling reads on this system, and
// which figure that is. A figure the system refuses, as another user's process is to a caller not
// root, is an error, never 0; so is a process the system gives none for, as a kernel thread or a
// zombie on Linux. A pid no process has is ErrNoProcess, and a system Sampling reads nothing on
// gives an error that wraps errors.ErrUnsupported.
func Footprint(pid int) (int64, FootprintKind, error) {
	switch {
	case !memoryReads:
		return 0, "", fmt.Errorf("proc: no process's footprint is read on this system: %w", errors.ErrUnsupported)
	case pid < 1:
		return 0, "", errNoProcess
	}
	n, state := memoryOf(pid)
	switch state {
	case figureRead:
		return n, footprintHere, nil
	case figureUnread:
		return 0, "", fmt.Errorf("proc: the system refused process %d's footprint: %w", pid, os.ErrPermission)
	case figureGone:
	}
	if _, err := StartOf(pid); err != nil {
		return 0, "", err
	}
	return 0, "", fmt.Errorf("proc: the system gives process %d no footprint, as it gives a kernel thread or a zombie none", pid)
}

// errNoTable is StartOf, Table and SelfAndChildren on a system none of them reads.
var errNoTable = fmt.Errorf("proc: the process table is not read on this system: %w", errors.ErrUnsupported)
