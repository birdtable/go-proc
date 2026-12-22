package proc

import (
	"fmt"
	"syscall" //nolint:depguard // arch.ports.23: whether a pid is still this process's unreaped child is told by waitid's errno, which package os does not name
)

// leaderAsk is what Run asks before each send by its program's pid: stillChild.
func leaderAsk() func(pid int) (bool, error) { return stillChild }

// stillChild is whether pid is a child of this process not yet reaped, running or exited, asked at
// once and leaving it unreaped: waitid with WNOHANG and WNOWAIT (waitidNow). While it is, no other
// process can have the pid. ECHILD is no: it was reaped, by a wait of this process or, with SIGCHLD
// ignored, by the kernel as it exited, and the pid may be another process's. exitedNow cannot be
// asked this: its kqueue answers alike for a child that has exited and for a pid no process has.
func stillChild(pid int) (bool, error) {
	for {
		switch errno := waitidNow(pid); errno {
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
