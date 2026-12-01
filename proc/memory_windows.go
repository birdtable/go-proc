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
