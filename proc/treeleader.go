package proc

import "os"

// Leader is a tree's leader, the program Start started, as go-proc holds it. On Unix it holds the
// *os.Process exec started, by which Wait and Release act, and on Linux a copy of the pidfd os
// took from clone for it, which Kill and Signal go by, as Kill says. On Windows it holds the handle
// of the process that CreateProcess returned, which made it in its jobs before its first
// instruction, and by which Kill ends it; and an *os.Process opened by its pid while that handle
// kept the pid its own, by which Wait reaps it and builds the *os.ProcessState Windows gives. Its
// methods may be called from several goroutines, as an *os.Process's may.
type Leader struct{ leading }

// Pid is the leader's process id, the one it was started with, and stays so after Wait and Release.
// Once the leader is reaped or released the pid may be another process's, so send no signal to it.
func (l *Leader) Pid() int { return l.pid() }

// Kill ends the leader at once, and it alone: Stop ends its tree. It answers as an *os.Process's
// Kill answers on its system: once the leader is reaped, os.ErrProcessDone on Unix and an error
// wrapping syscall.EINVAL on Windows. On Linux it goes by the pidfd os took from clone for the
// leader, which names the leader and no process that takes its pid after it, so a Kill reaches no
// other process even where SIGCHLD is ignored and the leader was reaped as it exited; a leader
// that has ended answers os.ErrProcessDone. It goes by the leader's pid instead, as on every other
// Unix, only where os holds no pidfd for it (as os.Process.WithHandle says: before Linux 5.4, or
// where a pidfd call or clone's CLONE_PIDFD is refused, as under QEMU's user mode), or where a
// seccomp filter refuses pidfd_send_signal: the signal 0 Start sends by the pidfd is refused as a
// call, with ENOSYS or EBADF, or with EPERM while a signal 0 by the pid is taken and a second one by
// the pidfd is EPERM again. An EPERM that the pid's signal 0 gives too is the leader's own refusal,
// and the pidfd is kept. On every Unix Wait waits for the exit leaving the pid held, then marks the
// leader ended and reaps it under the lock Kill sends under, so no Kill reaches a process that took
// the pid. A Wait that cannot wait so reaps nothing: it fails, as Wait says.
func (l *Leader) Kill() error { return l.kill() }

// Signal sends sig to the leader alone, as an *os.Process's Signal sends it. On Windows only
// os.Kill is sent, as Kill; any other signal is refused with syscall.EWINDOWS, as an *os.Process
// refuses it there, and nothing is sent: Interrupt asks a tree to stop.
func (l *Leader) Signal(sig os.Signal) error { return l.send(sig) }

// Wait waits for the leader to exit, reaps it, and gives its state as the system gives it, an
// *os.ProcessState on every system that has a tree. The tree's ID names nothing once the leader is
// reaped. A second Wait after one that reaped is an error. On Unix, when waiting for the exit with
// the pid still held fails (macOS, say, with no descriptor left for the kqueue), Wait gives that
// error and leaves the leader unreaped: Kill and Signal still go to it, and Wait may be called
// again. A leader already reaped elsewhere (another wait in this process, or SIGCHLD ignored) is
// ended as a reap ends it: each Wait gives an error saying so, wrapping syscall.ECHILD, and Kill and
// Signal are os.ErrProcessDone and send nothing. Two Waits of one Leader at once race in the same
// way: where one reaps the leader before the other's wait for its exit asks, the other, and every
// Wait after it, gives that error, though this Leader reaped the leader itself; no signal is sent
// either way, as the leader is ended by the reap. The reap lets go a tree started with
// Detached.EndWithParent, and ends nothing of it: what the leader left runs on, past this process too.
// Where the reaper that held the tree on Linux and macOS had died, or the hold cannot be let go, the
// error says so and the state is still the leader's. On Windows, Wait frees the leader's handle once
// it has reaped it; a Wait that fails leaves the handle to Release, or to the collector.
func (l *Leader) Wait() (*os.ProcessState, error) { return l.wait() }

// Release gives the leader up without a Wait: its reap is left to the system, and Kill, Signal and
// Wait are refused after it. On Windows it frees the leader's handle at once. A Leader dropped with
// neither a Wait that reaped nor a Release frees it when it is collected, as an *os.Process frees
// its own, so a caller that starts many trees and keeps only their IDs holds those handles until
// the collector runs. Neither lets go a tree started with Detached.EndWithParent: it still ends with
// this process, and what holds it, a reaper and a descriptor on Linux and macOS and a job's handle on
// Windows, stays until then. So on Linux and macOS, where something else in this process may reap the
// leader of such a tree (a wait-any loop, or SIGCHLD ignored), keep the Leader and call Wait instead:
// after Release, or once the Leader is dropped, nothing lets the reaper go, and it holds a group's id
// that a new group may take.
func (l *Leader) Release() error { return l.release() }
