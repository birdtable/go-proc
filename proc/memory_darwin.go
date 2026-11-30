package proc

import (
	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the system's processes and their parents are read by sysctl's kern.proc.all, in x/sys alone
)

// memoryReads is whether this system gives Sampling a figure, and disclaimHere whether it runs a
// Disclaim.
const (
	memoryReads  = true
	disclaimHere = true
)

// listProcesses is every process of the system by pid, with its parent and, where byResponsible,
// its responsible process: none where the list cannot be read.
func listProcesses(byResponsible bool) map[int]procEntry {
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil
	}
	procs := make(map[int]procEntry, len(all))
	for _, p := range all {
		pid := int(p.Proc.P_pid)
		one := procEntry{parent: int(p.Eproc.Ppid), responsible: pid}
		if byResponsible {
			if r, ok := responsibleFor(pid); ok {
				one.responsible = r
			}
		}
		procs[pid] = one
	}
	return procs
}

// memoryOf is pid's figure, its phys_footprint.
func memoryOf(pid int) (int64, figureState) { return footprint(pid) }

// responsibleOther is root's responsible process where that is another (Memory.Responsible): 0
// where root is its own, -1 where macOS would not say.
func responsibleOther(root int) int {
	switch r, ok := responsibleFor(root); {
	case !ok:
		return -1
	case r == root:
		return 0
	default:
		return r
	}
}
