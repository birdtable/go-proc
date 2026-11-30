// Package memory reads the machine's memory: its size, what is available without swapping, the
// swap in use, the kernel's own memory pressure and when the machine booted. It reads and returns
// the figures; it sets no threshold and maps no figure to a word, which is the caller's to do.
//
// On Linux Read reads /proc/meminfo, /proc/pressure/memory and /proc/stat through
// github.com/prometheus/procfs, its folder pinned to /proc whatever HOST_PROC says. On macOS it
// reads sysctls itself (hw.memsize, the page counts, vm.swapusage,
// kern.memorystatus_vm_pressure_level and kern.boottime), not by gopsutil, whose macOS build's
// purego takes over the runtime's cgo hooks when cgo is off. On every other system Read returns an
// error that matches errors.ErrUnsupported. It starts no program.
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
	// keeps for itself at boot, and hw.memsize on macOS.
	Total uint64
	// Available is the memory a program can take without the machine swapping: MemAvailable on
	// Linux, and on macOS the free, speculative, purgeable and file-backed pages, the figure
	// vm_stat's lines of those four names add up to. Nil when the system did not give it.
	Available *uint64
	// SwapUsed is the swap in use: SwapTotal less SwapFree on Linux, vm.swapusage's used on
	// macOS. Nil when the system did not give it; a machine with no swap gives 0.
	SwapUsed *uint64
	// Pressure is the kernel's own measure of how short memory is.
	Pressure Pressure
	// Boot is when the machine booted, to the second on Linux. The zero time when the system did
	// not give it.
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
