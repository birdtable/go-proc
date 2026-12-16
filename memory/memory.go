// Package memory reads the machine's memory: its size, what is available without swapping, what is
// in use, on macOS the page counts that make up what is available, the swap in use,
// the kernel's own memory pressure and when the machine booted. It reads and returns the figures;
// it sets no threshold and maps no figure to a word, which is the caller's to do.
//
// On Linux Read reads /proc/meminfo, /proc/pressure/memory and /proc/stat through
// github.com/prometheus/procfs, its folder pinned to /proc whatever HOST_PROC says. On macOS it
// reads sysctls itself (hw.memsize, vm.pagesize, vm.swapusage,
// kern.memorystatus_vm_pressure_level and kern.boottime), and the Mach host's VM statistics, for
// Available, InUse and the page counts, by one call of libSystem's host_statistics64 with no cgo,
// not by gopsutil, whose macOS build's purego takes over the runtime's cgo hooks when cgo is off.
// Every macOS size but Total and SwapUsed is page counts times the kernel's page size,
// vm.pagesize, not hw.pagesize, the task's, so a darwin/amd64 build that Rosetta translates on
// Apple silicon reads them as a native build does. On Windows it calls kernel32's
// GlobalMemoryStatusEx, GetSystemInfo and GetTickCount64
// and ntdll's NtQuerySystemInformation, each DLL loaded from the system folder alone. On every other system Read returns an error that
// matches errors.ErrUnsupported. It starts no program.
//
// A figure the system did not give is never a zero: a pointer field is nil, Pressure.Known is
// false and Boot is the zero time, and Unread says why, one line a figure. A Total that cannot be
// read is an error.
package memory

import (
	"fmt"
	"time"
)

// Reading is the machine's memory when Read was called. Every size is in bytes.
type Reading struct {
	// Total is the memory the machine has: MemTotal on Linux, which leaves out what the kernel
	// keeps for itself at boot, hw.memsize on macOS, and MEMORYSTATUSEX's ullTotalPhys on Windows.
	Total uint64
	// Available is the memory a program can take without the machine swapping: MemAvailable on
	// Linux, MEMORYSTATUSEX's ullAvailPhys on Windows, and on macOS Free + Purgeable + External,
	// from one host_statistics64 snapshot. The speculative pages are counted once, in External:
	// xnu counts a speculative page as pageable external when it queues it (vm_page_speculate,
	// osfmk/vm/vm_resident.c), so adding Speculative as well would count it twice. Nil when the
	// system did not give it.
	Available *uint64
	// InUse is the memory in use, as each system's own tools count it: MemTotal less MemAvailable
	// on Linux, ullTotalPhys less ullAvailPhys on Windows, and on macOS what Activity Monitor calls
	// Memory Used: app memory (the anonymous pages less the purgeable ones), wired memory and the
	// pages the compressor occupies, as host_statistics64's HOST_VM_INFO64 counts them, times the
	// kernel's page size. On macOS it is not Total less Available: Available there counts the
	// file-backed pages, which InUse leaves out as Activity Monitor does. Nil when the system did
	// not give it, and never above Total.
	InUse *uint64
	// Free, Speculative, Inactive, Purgeable and External are the pages of the HOST_VM_INFO64
	// snapshot Available is computed from on macOS, each times the kernel's page size: Free is
	// free_count less speculative_count, the pages no one holds; Speculative the pages read ahead
	// from files and not yet used, which External holds too; Inactive every page on the inactive
	// queue, anonymous and file-backed; Purgeable the pages an app marked as droppable; and
	// External the file-backed pages on the pageable queues, the active, inactive and speculative
	// ones. Inactive is given and counted in no other figure: whether to count it is the caller's
	// to decide, as its anonymous pages are reclaimed only by compressing or swapping them, and the
	// kernel splits the queue into anonymous and file-backed pages for no caller. Nil on Linux and
	// Windows, which give none of them, and when macOS did not give them.
	Free, Speculative, Inactive, Purgeable, External *uint64
	// SwapUsed is the swap in use: SwapTotal less SwapFree on Linux, vm.swapusage's used on
	// macOS, and on Windows the pages in use of every page file, as SystemPageFileInformation gives
	// them, times the page size. Not MEMORYSTATUSEX's page file figures, which are the commit limit
	// and what is left of it. Nil when the system did not give it; a machine with no swap gives 0.
	SwapUsed *uint64
	// Pressure is the kernel's own measure of how short memory is. Windows keeps none, so there
	// it is never Known.
	Pressure Pressure
	// Boot is when the machine booted, to the second on Linux. On Windows it is the tick count's
	// own reading, the time of the call less GetTickCount64, which moves in steps of the system
	// timer, 10 to 16 ms, and which a shutdown with Fast Startup, which hibernates the kernel,
	// does not restart. The zero time when the system did not give it.
	Boot time.Time
	// Unread is a line for each figure above the system did not give, naming the field and why.
	Unread []string
}

// Pressure is the kernel's memory pressure, in the kernel's own terms: each system fills its own
// fields, and the others stay zero.
type Pressure struct {
	// Known is whether the kernel gave a pressure. When it is false every other field is zero and
	// Unread says why.
	Known bool
	// Level is macOS's kern.memorystatus_vm_pressure_level as the kernel gives it: 1 normal,
	// 2 warning and 4 critical today. Zero on Linux.
	Level int
	// Some10 and Full10 are Linux's pressure stall figures for memory over the last ten seconds:
	// the percentage of time some task, and every task, was stalled waiting for memory. Zero on
	// macOS.
	Some10, Full10 float64
}

// Read reads the machine's memory. A Total it cannot read, and a system it reads none on, is an
// error and a zero Reading; any other figure it cannot read is left unset with a line in Unread.
func Read() (Reading, error) {
	r, err := read()
	if err != nil {
		return Reading{}, fmt.Errorf("memory: %w", err)
	}
	return r, nil
}
