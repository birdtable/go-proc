package load

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the CPUs' times are kernel32's GetSystemTimes, called by x/sys's loader from the system folder alone
)

// sample is GetSystemTimes with the processors it covers, on a machine of one processor group.
func sample() (cpuTimes, error) {
	kernel32 := windows.NewLazySystemDLL("kernel32.dll") // x/sys wraps neither call
	groups, _, err := kernel32.NewProc("GetActiveProcessorGroupCount").Call()
	if groups &= 0xffff; groups == 0 { // a WORD: the call leaves the bits above it undefined
		return cpuTimes{}, fmt.Errorf("GetActiveProcessorGroupCount: %w", err)
	}
	if err := oneGroup(groups); err != nil {
		return cpuTimes{}, err
	}
	n, err := Online()
	if err != nil {
		return cpuTimes{}, err
	}
	var idle, kernel, user windows.Filetime
	ok, _, err := kernel32.NewProc("GetSystemTimes").Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user))) //nolint:gosec // G103: the call writes the three times
	if ok == 0 {
		return cpuTimes{}, fmt.Errorf("GetSystemTimes: %w", err)
	}
	return cpuTimes{idle: ticks(idle), kernel: ticks(kernel), user: ticks(user), cpus: n}, nil
}

// oneGroup refuses a machine of more than one processor group: GetSystemTimes gives the times of the
// calling thread's primary group alone there, so its figure is not the machine's.
func oneGroup(groups uintptr) error {
	if groups > 1 {
		return fmt.Errorf("this machine has %d processor groups, and GetSystemTimes gives the times of one: %w", groups, errors.ErrUnsupported)
	}
	return nil
}

// ticks is f's count of 100 nanoseconds.
func ticks(f windows.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }
