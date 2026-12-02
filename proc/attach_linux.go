//go:build linux

package proc

import (
	"errors"
	"fmt"
	"syscall"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: Attach holds its process by pidfd_open, and reads its end by poll on it, which syscall does not give
)

// holdStart holds pid by a pidfd, which names that process and no later one with its pid; by its
// Born where the kernel or a filter refuses pidfd_open (ENOSYS, as before Linux 5.3, or EPERM).
func holdStart(pid int) (startHold, error) {
	fd, err := unix.PidfdOpen(pid, 0)
	switch {
	case err == nil:
		return pidfdHold(fd), nil
	case errors.Is(err, syscall.ESRCH), errors.Is(err, syscall.ENOENT):
		return nil, errNoProcess
	case errors.Is(err, syscall.ENOSYS), errors.Is(err, syscall.EPERM):
		return holdByBorn(pid, StartOf)
	}
	return nil, fmt.Errorf("proc: pidfd_open of process %d: %w", pid, err)
}

// pidfdHold is a pidfd of the process attached, readable once it has exited, reaped or not.
type pidfdHold int

func (p pidfdHold) still() bool {
	for {
		n, err := unix.Poll([]unix.PollFd{{Fd: int32(p), Events: unix.POLLIN}}, 0) //nolint:gosec // G115: a descriptor the kernel gave is an int, which poll keeps as an int32
		if !errors.Is(err, syscall.EINTR) {
			return err == nil && n == 0
		}
	}
}

func (p pidfdHold) release() error { return unix.Close(int(p)) }
