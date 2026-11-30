package proc

import (
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the process table is read by the kern.proc.all sysctl, whose struct is in x/sys alone
)

// tableHere is whether StartOf and Table read this system's process table, and footprintHere the
// figure Footprint gives.
const (
	tableHere     = true
	footprintHere = FootprintPhys
)

// startOf is pid's start, by the kern.proc.pid sysctl (leader).
func startOf(pid int) (Born, error) {
	_, born, err := leader(procRoot{}, pid)
	if err != nil {
		return Born{}, err
	}
	return Born{count: born, unit: time.Microsecond}, nil
}

// table is Table: one kern.proc.all sysctl, then for each process its path, by proc_pidpath, and
// its resident size and CPU time, by proc_pid_rusage. pid 0, the kernel's, is no process here.
func table() (map[int]Proc, error) {
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, fmt.Errorf("proc: listing the processes: %w", err)
	}
	procs := make(map[int]Proc, len(all))
	for i := range all {
		k := &all[i]
		pid := int(k.Proc.P_pid)
		if pid < 1 {
			continue
		}
		p := Proc{
			PID: pid, PPID: int(k.Eproc.Ppid), Group: int(k.Eproc.Pgid),
			Born: Born{count: startedAt(k), unit: time.Microsecond},
			Name: unix.ByteSliceToString(k.Proc.P_comm[:]),
		}
		if path, ok := pidPath(pid); ok {
			p.Name = filepath.Base(path)
		}
		switch info, state := rusage(pid); state {
		case figureGone:
			continue
		case figureRead:
			p.Resident, p.ResidentRead = int64(info[residentOffset/8]), true //nolint:gosec // G115: a resident size is far below 2^63 bytes
			p.CPU, p.CPURead = machTime(info[userOffset/8] + info[systemOffset/8])
		case figureUnread:
		}
		procs[pid] = p
	}
	return procs, nil
}

// machTime is n mach absolute time units, the unit of rusage_info's CPU times, as a Duration, and
// whether hw.tbfrequency, the units in a second, was read: 0 and false where it was not.
func machTime(n uint64) (time.Duration, bool) {
	f := tbFrequency()
	if f == 0 {
		return 0, false
	}
	return time.Duration(n/f*uint64(time.Second) + n%f*uint64(time.Second)/f), true //nolint:gosec // G115: a CPU time is far below 2^63 ns
}

// tbFrequency is hw.tbfrequency, read once: 24 MHz on Apple silicon, 1 GHz on Intel, 0 where the
// sysctl fails.
var tbFrequency = sync.OnceValue(func() uint64 { //nolint:gochecknoglobals // a sysctl read once per process
	f, err := unix.SysctlUint64("hw.tbfrequency")
	if err != nil {
		return 0
	}
	return f
})
