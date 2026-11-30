package proc

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a process's memory is read by kernel32's calls, in x/sys alone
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

// responsibleFor gives none: Windows has no responsible process.
func responsibleFor(int) (int, bool) { return 0, false }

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
func memoryOf(pid int) (int64, figureState) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)) //nolint:gosec // G115: a pid the snapshot gave
	switch {
	case errors.Is(err, windows.ERROR_INVALID_PARAMETER):
		return 0, figureGone
	case err != nil:
		return 0, figureUnread
	}
	defer windows.CloseHandle(h) //nolint:errcheck // a handle only read
	var code uint32
	if windows.GetExitCodeProcess(h, &code) == nil && code != stillActive {
		return 0, figureGone
	}
	m, ok := countersOf(h)
	if !ok {
		return 0, figureUnread
	}
	return int64(m.privateWorkingSet), figureRead //nolint:gosec // G115: a working set is far below 2^63 bytes
}

// countersOf is the memory counters of the process h opens, by K32GetProcessMemoryInfo, and
// whether Windows gave them.
func countersOf(h windows.Handle) (memoryCounters, bool) {
	m := memoryCounters{cb: uint32(unsafe.Sizeof(memoryCounters{}))}
	// kernel32.dll is loaded from the system folder alone, as createJob loads it.
	r, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo").Call(uintptr(h), uintptr(unsafe.Pointer(&m)), uintptr(m.cb)) //nolint:errcheck,gosec // G103: the call fills the struct Windows defines, by its address and size; a failure is its zero result
	return m, r != 0
}
