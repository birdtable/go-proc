//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package proc

import (
	"errors"
	"fmt"
	"os"
	"syscall" //nolint:depguard // arch.ports.23: WatchExits registers each process with a kqueue's EVFILT_PROC, which syscall gives
)

// kqueueExits is the watch on macOS and the BSDs: one kqueue, each pid registered with
// EVFILT_PROC, NOTE_EXIT and EV_ONESHOT, as exited's exitOf registers one child, and the read end
// of a pipe that wake writes to, registered with EVFILT_READ.
type kqueueExits struct {
	kq   int
	r, w *os.File
}

// newExitKernel is the kqueue watch, where StartOf reads a process's start: macOS. The other BSDs
// read none, so a pid given again could not be told from the one watched, and are refused.
func newExitKernel() (*kqueueExits, error) {
	if !tableHere {
		return nil, fmt.Errorf("proc: WatchExits: no process's start is read on this system, to tell a pid given again: %w", errors.ErrUnsupported)
	}
	kq, err := syscall.Kqueue()
	if err != nil {
		return nil, fmt.Errorf("proc: WatchExits: kqueue: %w", err)
	}
	syscall.CloseOnExec(kq)
	r, w, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("proc: WatchExits: the wake pipe: %w", err), syscall.Close(kq))
	}
	k := &kqueueExits{kq: kq, r: r, w: w}
	var ev syscall.Kevent_t
	syscall.SetKevent(&ev, int(r.Fd()), syscall.EVFILT_READ, syscall.EV_ADD)
	if err := k.change(ev); err != nil {
		return nil, errors.Join(fmt.Errorf("proc: WatchExits: the wake pipe's kevent: %w", err), k.close())
	}
	return k, nil
}

// change registers ev with the kqueue, again after an interrupted call.
func (k *kqueueExits) change(ev syscall.Kevent_t) error {
	for {
		_, err := syscall.Kevent(k.kq, []syscall.Kevent_t{ev}, nil, nil)
		switch {
		case err == nil:
			return nil
		case !errors.Is(err, syscall.EINTR):
			return fmt.Errorf("kevent: %w", err)
		}
	}
}

func (k *kqueueExits) add(pid int) (bool, error) {
	var ev syscall.Kevent_t
	syscall.SetKevent(&ev, pid, syscall.EVFILT_PROC, syscall.EV_ADD|syscall.EV_ONESHOT)
	ev.Fflags = syscall.NOTE_EXIT
	switch err := k.change(ev); {
	case errors.Is(err, syscall.ESRCH):
		// The kqueue finds no process that has not exited: only a reap removes one, and macOS gives
		// no exit notice of a process that has exited and is not yet reaped.
		return true, nil
	case err != nil:
		return false, fmt.Errorf("proc: watching process %d for its exit: %w", pid, err)
	}
	return false, nil
}

func (k *kqueueExits) remove(pid int) error {
	var ev syscall.Kevent_t
	syscall.SetKevent(&ev, pid, syscall.EVFILT_PROC, syscall.EV_DELETE)
	if err := k.change(ev); err != nil && !errors.Is(err, syscall.ENOENT) {
		return fmt.Errorf("proc: ending the watch of process %d: %w", pid, err)
	}
	return nil
}

func (k *kqueueExits) wait() ([]int, bool, error) {
	got := make([]syscall.Kevent_t, 64)
	for {
		n, err := syscall.Kevent(k.kq, nil, got, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return nil, false, fmt.Errorf("kevent: %w", err)
		}
		var pids []int
		woken := false
		for _, ev := range got[:n] {
			switch {
			case ev.Filter == syscall.EVFILT_READ:
				woken = true
			// A knote of EVFILT_PROC is the process's own, not its pid's: a NOTE_EXIT is the exit of the
			// process add registered, never of a later one given its pid, so it needs no second read.
			case ev.Filter == syscall.EVFILT_PROC && ev.Fflags&syscall.NOTE_EXIT != 0:
				pids = append(pids, int(ev.Ident)) //nolint:gosec // G115: the ident is a pid add registered
			}
		}
		return pids, woken, nil
	}
}

func (k *kqueueExits) wake() error {
	if _, err := k.w.Write([]byte{0}); err != nil {
		return fmt.Errorf("proc: waking the exit watcher's wait: %w", err)
	}
	return nil
}

func (k *kqueueExits) close() error {
	return errors.Join(syscall.Close(k.kq), k.r.Close(), k.w.Close())
}

// execWindow is whether pid answers a kill of 0, EPERM included: a process that exists, which the
// kern.proc.pid sysctl leaves out for a moment while its exec finishes. The kill sends nothing and
// waits the exec out, as liveIn's does, so a read after it lists the process.
func execWindow(pid int) bool {
	err := signalPid(syscall.Kill, pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
