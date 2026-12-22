package proc

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: whether a pid is still this process's unreaped child is asked by waitid with WNOHANG, which x/sys alone gives
)

// leaderAsk is what Run asks before each send by its program's pid: stillChild.
func leaderAsk() func(pid int) (bool, error) { return stillChild }

// stillChild is whether pid is a child of this process not yet reaped, running or exited, asked at
// once and leaving it unreaped: waitid with WNOHANG and WNOWAIT. While it is, no other process can
// have the pid. ECHILD is no: it was reaped, by a wait of this process or, with SIGCHLD ignored, by
// the kernel as it exited, and the pid may be another process's.
func stillChild(pid int) (bool, error) {
	for {
		var info unix.Siginfo
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT, nil)
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, unix.ECHILD):
			return false, nil
		case !errors.Is(err, unix.EINTR):
			return false, fmt.Errorf("asking whether process %d is still this process's child: %w", pid, err)
		}
	}
}
