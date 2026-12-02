//go:build linux

package proc

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the Leader signals its leader by the pidfd clone gave, pidfd_send_signal, which syscall does not give
)

// clonePidfd gives what holds the leader's pidfd once cmd's start has run: heldPidfd of a copy of
// the pidfd os took from clone for it (osPidfd, lent by withHandle, which detach gives as
// (*os.Process).WithHandle), which names the process clone made and no later one with its pid, so
// no pid the kernel freed and gave again can be opened by it, as pidfd_open after the start could
// where SIGCHLD is ignored and the leader was reaped as it exited. The func is called only after a
// start that worked, and before any Wait, after which os lends no handle.
func clonePidfd(cmd *process, withHandle func(*os.Process, func(uintptr)) error) func() *os.File {
	return func() *os.File {
		lend := func(f func(uintptr)) error { return withHandle(cmd.Process, f) }
		return heldPidfd(osPidfd(lend),
			func(f *os.File) error { return signalFD(f, 0) },
			func() error { return signalPid(syscall.Kill, cmd.Process.Pid, 0) })
	}
}

// osPidfd is a close-on-exec copy, the caller's to close, of the pidfd os holds for a process it
// started, which withHandle lends as that process's WithHandle does; or -1 where os holds none
// (os.ErrNoHandle: an older kernel, or one of the calls os checks refused, by the kernel or a
// filter) or the copy fails. The copy is made while withHandle holds the fd, so it is that process's.
func osPidfd(withHandle func(func(uintptr)) error) int {
	fd := -1
	err := withHandle(func(h uintptr) {
		if dup, err := unix.FcntlInt(h, unix.F_DUPFD_CLOEXEC, 0); err == nil {
			fd = dup
		}
	})
	if err != nil && fd >= 0 {
		_ = unix.Close(fd) //nolint:errcheck // a lend that fails gives no fd: a close that fails leaves nothing held
		fd = -1
	}
	return fd
}

// heldPidfd is fd, a copy of the pidfd os took from clone for the leader, as the Leader holds it,
// or nil, where the Leader sends by the leader's pid. After an EPERM the pid's signal 0 takes, the
// second probe's every answer but EPERM keeps fd too: an ESRCH is a leader that ended between the
// two, and the pid that took the signal 0 may be another process's; a 0 is a call that was not
// filtered, as for a set-user-ID leader that put its ids away and back between the calls.
func heldPidfd(fd int, probe func(*os.File) error, byPid func() error) *os.File {
	if fd < 0 {
		return nil
	}
	f := os.NewFile(uintptr(fd), "pidfd")
	err := probe(f)
	refused := errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EBADF) ||
		(errors.Is(err, unix.EPERM) && byPid() == nil && errors.Is(probe(f), unix.EPERM))
	if refused {
		_ = f.Close() //nolint:errcheck // the Leader then holds no fd: a close that fails leaves nothing it could send by
		return nil
	}
	return f
}

// signalFD sends sig to the process the pidfd fd names, by pidfd_send_signal: that process and no
// later one with its pid, so a leader that has ended answers ESRCH. It takes no pid, so none of the
// pids signalPid refuses can reach it. Only the Leader's send (sendTo) and its start probe
// (clonePidfd) call it, which TestEverySignalOnUnixGoesBySignalPid holds.
func signalFD(fd *os.File, sig syscall.Signal) error {
	return unix.PidfdSendSignal(int(fd.Fd()), sig, nil, 0)
}

// sendTo sends s to the leader, mu held and the leader not ended: by its pidfd where the Leader
// holds one (signalFD), and by its pid through signalPid where it does not.
func (l *leading) sendTo(s syscall.Signal) error {
	if l.fd != nil {
		return signalFD(l.fd, s)
	}
	return signalPid(l.sender, l.p.Pid, s)
}
