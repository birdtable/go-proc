package proc

import "time"

// OwnCPU reads the CPU time, user and system, of this process's own threads: every thread it has
// run, those that have ended included, from the process's start. It counts no child, whether
// waited for or not, and no other process this one started; a Unix caller reads its waited-for
// children by ChildrenCPU. It is monotonic over the process's life: a later read never gives less
// than an earlier one. On Unix it is getrusage(RUSAGE_SELF); on Windows it is GetProcessTimes of this
// process, kernel and user, which Windows keeps in 100 ns units. On every other system it is an
// error wrapping errors.ErrUnsupported.
func OwnCPU() (time.Duration, error) {
	return ownCPU()
}
