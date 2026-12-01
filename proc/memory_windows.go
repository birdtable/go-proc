package proc

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the system's processes, their parents, creation times and memory are read by kernel32's calls, in x/sys alone
)

// memoryReads is whether this system gives Sampling a figure, and disclaimHere whether it runs a
// Disclaim.
const (
	memoryReads  = true
	disclaimHere = false
)

// symbol is no private function: Windows has none to look up.
func symbol(string) uintptr { return 0 }

// responsibleOther is 0: Windows has no responsible process.
func responsibleOther(int) int { return 0 }

// listProcesses is every process of a Toolhelp snapshot by pid, with its parent: none where no
// snapshot is taken. Windows keeps a parent's pid after the parent exits, and gives the pid to a
// new process, so a process's parent is kept only where both were created, as GetProcessTimes
// gives it, the parent no later than the child: a process whose parent's pid now names a newer
// process, or whose times cannot be read, has none, 0.
func listProcesses(bool) map[int]procEntry {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap) //nolint:errcheck // a snapshot read in full
	procs, born := map[int]procEntry{}, map[int]uint64{}
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		pid := int(e.ProcessID)
		procs[pid] = procEntry{parent: int(e.ParentProcessID), responsible: pid}
		if t, _, err := createdAt(pid); err == nil {
			born[pid] = t
		}
	}
	for pid, p := range procs {
		child, ok := born[pid]
		if parent, known := born[p.parent]; !ok || !known || parent > child {
			p.parent = 0
			procs[pid] = p
		}
	}
	return procs
}

// memoryCounters is psapi.h's PROCESS_MEMORY_COUNTERS_EX2, whose PrivateWorkingSetSize is the
// figure (Windows 10 1809 and later).
type memoryCounters struct {
	cb, pageFaultCount                                                     uint32
	peakWorkingSet, workingSet, peakPagedPool, pagedPool, peakNonPagedPool uintptr
	nonPagedPool, pagefile, peakPagefile, private, privateWorkingSet       uintptr
	sharedCommit                                                           uintptr
}

// memoryOf is pid's figure, its private working set, by K32GetProcessMemoryInfo. A process that has
// exited is gone; one that cannot be opened or read, as another user's, is unread.
func memoryOf(pid int) (n int64, state figureState) {
	state = onLive(uint32(pid), func(h windows.Handle) figureState { //nolint:gosec // G115: a pid the snapshot gave
		m, ok := countersOf(h)
		if !ok {
			return figureUnread
		}
		n = int64(m.privateWorkingSet) //nolint:gosec // G115: a working set is far below 2^63 bytes
		return figureRead
	})
	return n, state
}

// onLive opens pid and gives read the handle while the process runs, and says what read said: a
// process that has exited is gone, and one that would not open, as a protected process will not, is
// unread.
func onLive(pid uint32, read func(windows.Handle) figureState) figureState {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	switch {
	case errors.Is(err, windows.ERROR_INVALID_PARAMETER):
		return figureGone
	case err != nil:
		return figureUnread
	}
	defer windows.CloseHandle(h) //nolint:errcheck // a handle only read
	var code uint32
	if windows.GetExitCodeProcess(h, &code) == nil && code != stillActive {
		return figureGone
	}
	return read(h)
}

// countersOf is the memory counters of the process h opens, by K32GetProcessMemoryInfo, and
// whether Windows gave them.
func countersOf(h windows.Handle) (memoryCounters, bool) {
	m := memoryCounters{cb: uint32(unsafe.Sizeof(memoryCounters{}))}
	// kernel32.dll is loaded from the system folder alone, as createJob loads it.
	r, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo").Call(uintptr(h), uintptr(unsafe.Pointer(&m)), uintptr(m.cb)) //nolint:errcheck,gosec // G103: the call fills the struct Windows defines, by its address and size; a failure is its zero result
	return m, r != 0
}
