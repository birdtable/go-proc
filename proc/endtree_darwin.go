//go:build darwin

package proc

import "golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the process table is read by the kern.proc sysctls, whose struct is in x/sys alone

// processEntry reads the parent, group, start time and state of process pid by the kern.proc.pid
// sysctl. A zombie (5) or a process exiting (P_WEXIT) has exited. A pid no process has is errNoProcess.
func processEntry(_ procRoot, pid int) (tabEntry, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.pid", pid)
	if err != nil {
		return tabEntry{}, err
	}
	if len(procs) == 0 || int(procs[0].Proc.P_pid) != pid {
		return tabEntry{}, errNoProcess
	}
	return entryOf(&procs[0]), nil
}

// processTable reads every process by the kern.proc.all sysctl, in one call the kernel answers from
// one list taken under its lock.
func processTable(procRoot) (map[int]tabEntry, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	tab := make(map[int]tabEntry, len(procs))
	for i := range procs {
		tab[int(procs[i].Proc.P_pid)] = entryOf(&procs[i])
	}
	return tab, nil
}

// entryOf is p as the ending reads it.
func entryOf(p *unix.KinfoProc) tabEntry {
	return tabEntry{ppid: int(p.Eproc.Ppid), pgid: int(p.Eproc.Pgid), born: startedAt(p), dead: p.Proc.P_stat == 5 || p.Proc.P_flag&0x2000 != 0}
}

// runCgroupsEnder ends no container here: a process is in no cgroup to end whole.
func runCgroupsEnder(procRoot) func(map[int]uint64) error { return nil }
