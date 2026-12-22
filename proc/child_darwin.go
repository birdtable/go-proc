package proc

import (
	"fmt"
	"syscall" //nolint:depguard // arch.ports.23: whether a pid is still this process's unreaped child is asked by libSystem's waitid, whose options and errors package os does not name
	"unsafe"
)

const (
	// waitPID is <sys/wait.h>'s P_PID, waitid's idtype for the one process its id names.
	waitPID = 1
	// siginfoSize is the size of <sys/signal.h>'s siginfo_t, as clang gives it on macOS 27.
	siginfoSize = 104
)

// stillChild is whether pid is a child of this process not yet reaped, running or exited, asked at
// once and leaving it unreaped: waitid with WNOHANG and WNOWAIT. While it is, no other process can
// have the pid. ECHILD is no: it was reaped, by a wait of this process or, with SIGCHLD ignored, by
// the kernel as it exited, and the pid may be another process's. exitedNow cannot be asked this: its
// kqueue answers alike for a child that has exited and for a pid no process has.
func stillChild(pid int) (bool, error) {
	for {
		var info [siginfoSize / 8]uint64
		// waitid fills the siginfo by its address (G103), which nothing here reads.
		_, _, errno := syscall6(waitidAddr, waitPID, uintptr(pid), uintptr(unsafe.Pointer(&info)), syscall.WEXITED|syscall.WNOHANG|syscall.WNOWAIT, 0, 0) //nolint:gosec // see above
		switch errno {
		case 0:
			return true, nil
		case syscall.ECHILD:
			return false, nil
		case syscall.EINTR:
		default:
			return false, fmt.Errorf("asking whether process %d is still this process's child: %w", pid, errno)
		}
	}
}
