//go:build linux

package proc

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the Leader signals its leader by the pidfd clone gave, pidfd_send_signal, which syscall does not give
)

// clonePidfd asks cmd's start for the leader's pidfd from clone itself, CLONE_PIDFD through
// SysProcAttr.PidFD, which names the process clone made and no later one with its pid, so no pid
// the kernel freed and gave again can be opened by it, as pidfd_open after the start could where
// SIGCHLD is ignored and the leader was reaped as it exited. cmd's SysProcAttr is set. It gives what
// holds the fd once the start has run: heldPidfd of it, -1 where the kernel gave none, with signal
// 0 by signalFD for its probe and signal 0 by the leader's pid, through signalPid, for the pid's
// answer, asked while the leader is unreaped, so the pid is still its own. It is called only after
// a start that worked; on one that failed syscall has closed the fd.
func clonePidfd(cmd *process) func() *os.File {
	fd := -1
	cmd.SysProcAttr.PidFD = &fd
	return func() *os.File {
		return heldPidfd(fd,
			func(f *os.File) error { return signalFD(f, 0) },
			func() error { return signalPid(syscall.Kill, cmd.Process.Pid, 0) })
	}
}

// heldPidfd is fd, the pidfd a clone gave for the leader, as the Leader holds it, or nil, where the
// Leader sends by the leader's pid. That is where fd is -1, as a kernel with no CLONE_PIDFD gives
// (before Linux 5.2, which is also every kernel with no pidfd_send_signal), or where probe, a
// signal 0 by fd, is refused as a call: ENOSYS or EBADF, as a seccomp filter refuses it, or EPERM
// where byPid, a signal 0 by the leader's pid, is taken, so it is the call a filter refuses and not
// the leader, which kill would refuse as well. fd is closed then. Every other answer keeps fd: 0;
// ESRCH, a leader that has already ended, which every send by fd then answers, as
// os.ErrProcessDone; and an EPERM the pid's signal 0 is refused too, as for a set-user-ID leader
// that changed its ids, or answered ESRCH. After an EPERM the pid's signal 0 takes, probe is asked
// again, and an ESRCH there keeps fd too: the leader ended between the two, and the pid that took
// the signal 0 may be another process's. None of these falls back to a pid another process may
// have by the time a Kill is sent.
func heldPidfd(fd int, probe func(*os.File) error, byPid func() error) *os.File {
	if fd < 0 {
		return nil
	}
	f := os.NewFile(uintptr(fd), "pidfd")
	err := probe(f)
	refused := errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EBADF) ||
		(errors.Is(err, unix.EPERM) && byPid() == nil && !errors.Is(probe(f), unix.ESRCH))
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
