package proc

import (
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: a process's start and whether it has exited are read by the kern.proc.pid sysctl, whose struct is in x/sys alone
)

// holdStart holds pid by its start time, as liveStart reads it.
func holdStart(pid int) (startHold, error) { return holdByBorn(pid, liveStart) }

// liveStart is pid's start, as StartOf reads it, and ErrNoProcess for a process that has exited or
// is exiting and is not yet reaped, as entryOf reads it dead: macOS still lists such a process,
// with its start, but gives no figure for it.
func liveStart(pid int) (Born, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.pid", pid)
	if err != nil {
		return Born{}, err
	}
	if len(procs) == 0 || int(procs[0].Proc.P_pid) != pid {
		return Born{}, errNoProcess
	}
	e := entryOf(&procs[0])
	if e.dead {
		return Born{}, errNoProcess
	}
	return Born{count: e.born, unit: time.Microsecond}, nil
}
