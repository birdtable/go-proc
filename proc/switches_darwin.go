package proc

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

// switchesHere is whether SwitchesOf reads this system.
const switchesHere = true

const (
	// <sys/proc_info.h>'s PROC_PIDTASKINFO, the size of its struct proc_taskinfo and the offset of
	// its int32_t pti_csw, as clang gives them on macOS 27.
	procPidTaskInfo = 4
	taskInfoSize    = 96
	cswOffset       = 80
)

// switchesOf is pid's switches: Total alone, pti_csw of its struct proc_taskinfo (taskInfo).
func switchesOf(pid int) (Switches, error) {
	info, state := taskInfo(pid)
	switch state {
	case figureGone:
		return Switches{}, errNoProcess
	case figureUnread:
		return Switches{}, fmt.Errorf("proc: macOS gave no task info for process %d, as it gives none of another user's process to a caller not root, nor of one ended and not yet reaped: %w", pid, os.ErrPermission)
	case figureRead:
	}
	csw := info[cswOffset/4]
	if csw < 0 {
		return Switches{}, fmt.Errorf("proc: macOS gave process %d a negative count of context switches, %d", pid, csw)
	}
	return Switches{Total: uint64(csw), TotalRead: true}, nil
}

// taskInfo is pid's struct proc_taskinfo, by proc_pidinfo's PROC_PIDTASKINFO, as 4-byte words, and
// whether it was read, the process gone, or the struct refused: all zero but where read.
func taskInfo(pid int) ([taskInfoSize / 4]int32, figureState) {
	var info [taskInfoSize / 4]int32
	// proc_pidinfo fills the struct by its address (G103) and gives the bytes it wrote as a C int, 0
	// or less on a failure, whose errno is not read: a failure is told by whether the process is
	// still there, as rusage tells one.
	r, _, _ := syscall6(pidInfoAddr, uintptr(pid), procPidTaskInfo, 0, uintptr(unsafe.Pointer(&info)), taskInfoSize, 0) //nolint:errcheck,gosec // see above
	switch {
	case int32(r) == taskInfoSize: //nolint:gosec // G115: the C int proc_pidinfo gives
		return info, figureRead
	case errors.Is(signalPid(syscall.Kill, pid, 0), syscall.ESRCH):
		return [taskInfoSize / 4]int32{}, figureGone
	}
	return [taskInfoSize / 4]int32{}, figureUnread
}
