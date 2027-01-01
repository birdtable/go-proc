package proc

import (
	"errors"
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
		p := procFrom(&all[i])
		if p.PID < 1 {
			continue
		}
		if figured(&p) {
			procs[p.PID] = p
		}
	}
	return procs, nil
}

// procFrom is k's Proc, its name the first 16 bytes and its figures not read.
func procFrom(k *unix.KinfoProc) Proc {
	return Proc{
		PID: int(k.Proc.P_pid), PPID: int(k.Eproc.Ppid), Group: int(k.Eproc.Pgid),
		Born: Born{count: startedAt(k), unit: time.Microsecond},
		Name: unix.ByteSliceToString(k.Proc.P_comm[:]),
	}
}

// figured gives p its name by proc_pidpath and its figures by proc_pid_rusage, where macOS gives
// them, and is false where p's process is gone.
func figured(p *Proc) bool {
	if path, ok := pidPath(p.PID); ok {
		p.Name = filepath.Base(path)
	}
	switch info, state := rusage(p.PID); state {
	case figureGone:
		return false
	case figureRead:
		p.Resident, p.ResidentRead = int64(info[residentOffset/8]), true //nolint:gosec // G115: a resident size is far below 2^63 bytes
		p.CPU, p.CPURead = machTime(info[userOffset/8] + info[systemOffset/8])
	case figureUnread:
	}
	return true
}

// tableNear is what SelfAndChildren keeps its processes from: self and the pids childPids lists, each
// by its struct proc_bsdinfo. It makes no kern.proc.all call, whose list waits for each process of the
// system that is in the part of an exec that reads the new image (xnu-12377.121.6
// bsd/kern/kern_proc.c:4275, proc_iterate's proc_transwait). kern.proc.pid waits so for its one pid,
// and the calls here do not call proc_transwait. That is read from the source, and was not measured.
func tableNear(self int) (map[int]Proc, error) {
	kids, err := childPids(self)
	if err != nil {
		return nil, err
	}
	return nearOf(self, kids, bsdInfoOf, refusedChild)
}

// nearOf is the Procs of self and of kids, each by info. macOS refuses that struct for a process of
// another user to a caller not root: a kid so refused, and it alone, is read by refused. Self refused,
// or gone, is left out, as a kid gone is.
func nearOf(self int, kids []int, info func(pid int) (bsdInfo, figureState), refused func(pid int) (Proc, error)) (map[int]Proc, error) {
	procs := make(map[int]Proc, len(kids)+1)
	for _, pid := range append([]int{self}, kids...) {
		var p Proc
		b, state := info(pid)
		switch {
		case state == figureRead:
			p = b.proc(pid)
		case state == figureUnread && pid != self:
			var err error
			if p, err = refused(pid); errors.Is(err, errNoProcess) {
				continue
			} else if err != nil {
				return nil, fmt.Errorf("proc: reading the child %d: %w", pid, err)
			}
		default:
			continue
		}
		if figured(&p) {
			procs[pid] = p
		}
	}
	return procs, nil
}

// refusedChild is the Proc of a child whose struct proc_bsdinfo macOS refused, by the kern.proc.pid
// sysctl, which it gives for any user's process. A pid no process has is errNoProcess.
func refusedChild(pid int) (Proc, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.pid", pid)
	if err != nil {
		return Proc{}, fmt.Errorf("by its sysctl: %w", err)
	}
	if len(procs) == 0 || int(procs[0].Proc.P_pid) != pid {
		return Proc{}, errNoProcess
	}
	return procFrom(&procs[0]), nil
}

// proc is b's Proc, as procFrom gives it: the name's first 16 bytes, as p_comm holds them, and no
// figure read.
func (b *bsdInfo) proc(pid int) Proc {
	return Proc{
		PID: pid, PPID: int(b.ppid), Group: int(b.pgid),
		Born: Born{count: b.startSec*1_000_000 + b.startUsec, unit: time.Microsecond},
		Name: unix.ByteSliceToString(b.name[:16]),
	}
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
