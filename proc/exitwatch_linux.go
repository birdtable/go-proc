//go:build linux

package proc

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: WatchExits holds each process by pidfd_open and waits on them with epoll, which syscall does not give
)

// epollExits is the watch on Linux: a pidfd of each process watched, which names that process and
// no later one with its pid and is readable once it has exited, reaped or not, as Attach's
// pidfdHold reads it; all in one epoll set, with the read end of a pipe that wake writes to.
type epollExits struct {
	ep   int
	r, w *os.File

	mu    sync.Mutex
	pids  map[int]int // the pid of each pidfd watched
	pidfd map[int]int // the pidfd of each pid watched
}

// newExitKernel is the epoll watch, refused where the kernel or a filter refuses pidfd_open, as a
// pidfd of this process shows.
func newExitKernel() (*epollExits, error) {
	self, err := unix.PidfdOpen(os.Getpid(), 0)
	switch {
	case errors.Is(err, unix.ENOSYS), errors.Is(err, unix.EPERM):
		return nil, fmt.Errorf("proc: WatchExits: pidfd_open: %w: %w", err, errors.ErrUnsupported)
	case err != nil:
		return nil, fmt.Errorf("proc: WatchExits: pidfd_open: %w", err)
	}
	if err := unix.Close(self); err != nil {
		return nil, fmt.Errorf("proc: WatchExits: closing a pidfd: %w", err)
	}
	ep, err := unix.EpollCreate1(unix.EPOLL_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("proc: WatchExits: epoll_create1: %w", err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("proc: WatchExits: the wake pipe: %w", err), unix.Close(ep))
	}
	k := &epollExits{ep: ep, r: r, w: w, pids: map[int]int{}, pidfd: map[int]int{}}
	rfd := int(r.Fd())
	ev := unix.EpollEvent{Events: unix.EPOLLIN, Fd: int32(rfd)} //nolint:gosec // G115: a descriptor the kernel gave, which epoll keeps as an int32
	if err := unix.EpollCtl(ep, unix.EPOLL_CTL_ADD, rfd, &ev); err != nil {
		return nil, errors.Join(fmt.Errorf("proc: WatchExits: the wake pipe's epoll_ctl: %w", err), k.close())
	}
	return k, nil
}

func (k *epollExits) add(pid int) (bool, error) {
	fd, err := unix.PidfdOpen(pid, 0)
	switch {
	case errors.Is(err, unix.ESRCH):
		return true, nil
	case errors.Is(err, unix.ENOENT), errors.Is(err, unix.EINVAL):
		// A task that is no thread group's leader: pidfd_open answers ENOENT from Linux 6.16 and
		// EINVAL before, and a reaped one ESRCH. Its /proc/<pid>/stat, which StartOf read, is a
		// thread's, so the pid names a thread and no process, and its end is no process's exit.
		return false, fmt.Errorf("proc: watching process %d for its exit: the pid names a thread and no process: pidfd_open: %w", pid, err)
	case err != nil:
		return false, fmt.Errorf("proc: watching process %d for its exit: pidfd_open: %w", pid, err)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	ev := unix.EpollEvent{Events: unix.EPOLLIN, Fd: int32(fd)} //nolint:gosec // G115: a descriptor the kernel gave, which epoll keeps as an int32
	if err := unix.EpollCtl(k.ep, unix.EPOLL_CTL_ADD, fd, &ev); err != nil {
		return false, errors.Join(fmt.Errorf("proc: watching process %d for its exit: epoll_ctl: %w", pid, err), unix.Close(fd))
	}
	k.pids[fd], k.pidfd[pid] = pid, fd
	return false, nil
}

func (k *epollExits) remove(pid int) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.drop(pid)
}

// drop ends the watch of pid and closes its pidfd, mu held. Closing the pidfd takes it out of the
// epoll set too.
func (k *epollExits) drop(pid int) error {
	fd, ok := k.pidfd[pid]
	if !ok {
		return nil
	}
	delete(k.pidfd, pid)
	delete(k.pids, fd)
	if err := unix.Close(fd); err != nil {
		return fmt.Errorf("proc: ending the watch of process %d: %w", pid, err)
	}
	return nil
}

func (k *epollExits) wait() ([]int, bool, error) {
	got := make([]unix.EpollEvent, 64)
	rfd := int32(k.r.Fd()) //nolint:gosec // G115: a descriptor os gave, as epoll keeps it
	for {
		n, err := unix.EpollWait(k.ep, got, -1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return nil, false, fmt.Errorf("epoll_wait: %w", err)
		}
		var pids []int
		woken := false
		k.mu.Lock()
		for _, ev := range got[:n] {
			fd := int(ev.Fd)
			pid, ok := k.pids[fd]
			switch {
			case ev.Fd == rfd:
				woken = true
			case !ok || !exitedFD(fd):
				// A pidfd remove closed after the event was read, whose number a later pidfd
				// may have taken: only a readable one is an exit.
			default:
				pids = append(pids, pid)
				if err := k.drop(pid); err != nil {
					k.mu.Unlock()
					return nil, false, err
				}
			}
		}
		k.mu.Unlock()
		return pids, woken, nil
	}
}

// exitedFD is whether the pidfd fd is readable now: its process has exited.
func exitedFD(fd int) bool {
	for {
		n, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 0) //nolint:gosec // G115: a descriptor the kernel gave is an int, which poll keeps as an int32
		if !errors.Is(err, unix.EINTR) {
			return err == nil && n == 1
		}
	}
}

func (k *epollExits) wake() error {
	if _, err := k.w.Write([]byte{0}); err != nil {
		return fmt.Errorf("proc: waking the exit watcher's wait: %w", err)
	}
	return nil
}

func (k *epollExits) close() error {
	k.mu.Lock()
	errs := []error{unix.Close(k.ep), k.r.Close(), k.w.Close()}
	for pid := range k.pidfd {
		errs = append(errs, k.drop(pid))
	}
	k.mu.Unlock()
	return errors.Join(errs...)
}

// execWindow is false: on Linux a process's /proc/<pid>/stat stays while its exec runs, so a read
// that finds none is a pid no process has.
func execWindow(int) bool { return false }
