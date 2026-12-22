package proc

import (
	"errors"
	"fmt"
	"math"
)

// Thread is one thread of a process, as ThreadsOf reads it. ID and Born together name it: an id is
// used again once its thread has ended, so two reads' rows are matched by both.
type Thread struct {
	// ID is the system's id of the thread. On Linux the first thread's is the process's pid.
	ID int
	// Name is the thread's own name: on Linux its comm, at most 15 bytes, and more for a kernel
	// thread. The program sets it, to any bytes but NUL, a newline or a terminal's escape among
	// them: quote it to print it.
	Name string
	// Born is when the thread started, in the units StartOf's is in. ID and Born are a thread's, not
	// a process's, whatever they look like: neither is for AddBorn, nor for a signal.
	Born Born
	// Switches is the thread's own, each figure with its Read, as SwitchesOf's are.
	Switches Switches
}

// ThreadsOf is each thread the system lists for process pid, in order of ID, with its own context
// switches: read twice, over a window, it tells which of a process's threads woke in it, where
// SwitchesOf gives their sum alone.
//
// It reads Linux alone, from /proc/<pid>/task. Of two reads, a row in the second alone is a thread
// that started in the window, and one in the first alone a thread that ended in it; one that
// started and ended between them is in neither. A first thread that has ended stays listed, its
// counts with it, while others run. The calling process's rows are those of its living threads,
// where SwitchesOf gives it its own total, its ended threads' included, so they need not sum to
// that.
//
// When a thread other than the first calls exec, it takes the first one's ID and Born and keeps its
// own counts, so across an exec the first thread's two counts are not comparable, up or down, and a
// row read during one can hold figures of both. Every other thread ends at an exec, so its row is
// gone from the next read.
//
// A pid no process has is ErrNoProcess, and so is the id of a thread that is not its process's
// first, which Linux's /proc opens as if it were a pid. A process whose threads the system refuses
// to list, as another user's below a /proc mounted hidepid=noaccess, is an error wrapping
// os.ErrPermission, and a /proc that gives no boot and namespaces to read a start in, as one mounted
// subset=pid, is an error too. On every other system it is no rows and an error wrapping
// errors.ErrUnsupported: macOS counts no thread's switches apart from its process's, and Windows's
// are not read.
func ThreadsOf(pid int) ([]Thread, error) {
	switch {
	case !threadsHere:
		return nil, errNoThreads
	case pid < 1 || pid > math.MaxInt32:
		return nil, errNoProcess
	}
	return threadsOf(pid)
}

// errNoThreads is ThreadsOf on a system it does not read.
var errNoThreads = fmt.Errorf("proc: no process's context switches are read thread by thread on this system: %w", errors.ErrUnsupported)
