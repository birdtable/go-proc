package proc

import (
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the test reads its own thread's CPU time by GetThreadTimes, which x/sys does not wrap, from kernel32
)

// threadCPU is the kernel and user time of the calling thread, by GetThreadTimes of its
// pseudo-handle.
func threadCPU() (time.Duration, error) {
	var created, exited, kernel, user windows.Filetime
	r, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetThreadTimes").Call(
		uintptr(windows.CurrentThread()),
		uintptr(unsafe.Pointer(&created)), //nolint:gosec // G103: the call fills the FILETIME Windows defines, by its address
		uintptr(unsafe.Pointer(&exited)),  //nolint:gosec // G103: as above
		uintptr(unsafe.Pointer(&kernel)),  //nolint:gosec // G103: as above
		uintptr(unsafe.Pointer(&user)),    //nolint:gosec // G103: as above
	)
	if r == 0 {
		return 0, fmt.Errorf("GetThreadTimes of this thread: %w", err)
	}
	return time.Duration(filetimeCount(kernel)+filetimeCount(user)) * 100, nil
}
