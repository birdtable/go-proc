//go:build linux

package proc

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
)

// TestALeaderWithAPidfdSendsByIt: a Leader holding a copy of the pidfd os took from clone at its
// start (clonePidfd, by os's own WithHandle) sends Kill by that fd and not by its pid. The row starts two held programs: the first with a pidfd, as
// detach starts a leader, the second without, and gives a Leader the first's fd and the second's
// *os.Process, so its pid is another live process's, as a reused pid would be. Kill ends the first,
// the second runs on, and the pid sender records no send. Once the first is reaped, a second Kill
// is os.ErrProcessDone, the fd's ESRCH, and the second still runs. The start's own probe, signal 0
// by the fd, kept it, as a Linux with pidfd_send_signal keeps it.
//
// What it costs when this fails: a Kill or Signal with no Wait before it goes by the pid, and where
// SIGCHLD is ignored the kernel frees that pid at the leader's exit, so the signal can reach a
// process that took it.
func TestALeaderWithAPidfdSendsByIt(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	named := &process{Path: exe, Args: []string{exe, helperMode + "hold"}, SysProcAttr: &syscall.SysProcAttr{}}
	other := &process{Path: exe, Args: []string{exe, helperMode + "hold"}}
	held := clonePidfd(named, (*os.Process).WithHandle)
	for _, c := range []*process{named, other} {
		if err := startTestProcess(c); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			// Unreaped until Wait, so the pid is still c's.
			if c.ProcessState == nil {
				_ = signalPid(syscall.Kill, c.Process.Pid, syscall.SIGKILL)
				_ = c.Wait()
			}
		})
	}
	fd := held()
	if fd == nil {
		t.Fatal("the start gave the leader no pidfd it holds: the kernel gave none, or refused the probe, where CI's Linux gives one")
	}
	l := asLeader(other.Process, fd)
	t.Cleanup(func() { _ = l.end(syscall.EINVAL) })
	byPid := 0
	l.sender = func(int, syscall.Signal) error {
		byPid++
		return errors.New("a send by pid")
	}
	if err := l.kill(); err != nil {
		// The program the fd names was not killed, so its Wait would block until the test binary's
		// timeout: fail here, and the cleanup kills it by its pid.
		t.Fatalf("the Kill gave %v, want nil; %d sends went by the pid", err, byPid)
	}
	_ = named.Wait() // the kill's own exit, read from its state below
	ws, _ := named.ProcessState.Sys().(syscall.WaitStatus)
	afterErr := l.kill()
	otherExited, nowErr := exitedNow(other.Process.Pid)
	var wrong []string
	if !ws.Signaled() || ws.Signal() != syscall.SIGKILL {
		wrong = append(wrong, fmt.Sprintf("the program the fd names ended as %v, want killed by SIGKILL", named.ProcessState))
	}
	if !errors.Is(afterErr, os.ErrProcessDone) {
		wrong = append(wrong, fmt.Sprintf("the Kill after its reap gave %v, want os.ErrProcessDone", afterErr))
	}
	if otherExited || nowErr != nil {
		wrong = append(wrong, fmt.Sprintf("the program the pid names: exited %v, %v; want it running", otherExited, nowErr))
	}
	if byPid != 0 {
		wrong = append(wrong, fmt.Sprintf("%d sends went by the pid, want none", byPid))
	}
	if len(wrong) > 0 {
		t.Fatal(strings.Join(wrong, "; "))
	}
}

// TestADetachedStartSetsNoPidFD: the attr detach hands os, as detachFromTerminal and clonePidfd
// leave it before the start, asks clone for no pidfd: os asks for one itself, only where its check
// found clone's CLONE_PIDFD works, and clonePidfd takes a copy of that one.
//
// What it costs when this fails: os passes a PidFD its caller set to clone as it is, so on a host
// where clone refuses CLONE_PIDFD, as QEMU's user mode before 8.0 refuses it, every Start fails with
// EINVAL, where os would have left the flag out and the Leader sent by the pid.
func TestADetachedStartSetsNoPidFD(t *testing.T) {
	t.Parallel()
	c := &process{Path: "/bin/true", Args: []string{"/bin/true"}}
	detachFromTerminal(c)
	_ = clonePidfd(c, (*os.Process).WithHandle)
	if c.SysProcAttr == nil || c.SysProcAttr.PidFD != nil {
		t.Fatalf("the attr detach hands os is %+v, want Setsid and no PidFD: os asks clone for the pidfd itself", c.SysProcAttr)
	}
}

// TestALeaderWithNoPidfdFromOsSendsByThePid: where os holds no pidfd for the leader, so its
// WithHandle refuses with os.ErrNoHandle, as on a kernel before 5.4 or where os found a pidfd call
// or clone's CLONE_PIDFD refused, clonePidfd asks os and holds nothing, and the Leader asLeader
// makes of it sends Kill by the leader's pid, once, as on every other Unix.
//
// What it costs when this fails: where os took no pidfd, proc holds one os did not check, or none
// it asked os for, so a host os found no pidfd on gets a Leader whose Kill goes by an fd it may not
// send by, or goes nowhere.
func TestALeaderWithNoPidfdFromOsSendsByThePid(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := &process{Path: exe, Args: []string{exe, helperMode + "hold"}}
	lent := 0
	held := clonePidfd(c, func(*os.Process, func(uintptr)) error {
		lent++
		return os.ErrNoHandle
	})
	if err := startTestProcess(c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Unreaped until Wait, so the pid is still c's.
		if c.ProcessState == nil {
			_ = signalPid(syscall.Kill, c.Process.Pid, syscall.SIGKILL)
			_ = c.Wait()
		}
	})
	fd := held()
	if fd != nil {
		_ = fd.Close()
		t.Fatalf("clonePidfd held %v where os lent no pidfd, want nil: the Leader sends by the pid", fd)
	}
	l := asLeader(c.Process, fd)
	t.Cleanup(func() { _ = l.end(syscall.EINVAL) })
	var sent []string
	l.sender = func(pid int, sig syscall.Signal) error {
		sent = append(sent, fmt.Sprintf("%v to %d", sig, pid))
		return signalPid(syscall.Kill, pid, sig)
	}
	if err := l.kill(); err != nil {
		t.Fatalf("the Kill gave %v, want nil; sent by the pid: %q", err, sent)
	}
	_ = c.Wait() // the kill's own exit, read from its state below
	ws, _ := c.ProcessState.Sys().(syscall.WaitStatus)
	want := fmt.Sprintf("%v to %d", syscall.SIGKILL, c.Process.Pid)
	if lent != 1 || len(sent) != 1 || sent[0] != want || !ws.Signaled() || ws.Signal() != syscall.SIGKILL {
		t.Fatalf("os asked for its pidfd %d times, want 1; sent by the pid %q, want [%q]; the leader ended as %v, want killed by SIGKILL", lent, sent, want, c.ProcessState)
	}
}

// TestAPidfdIsHeldOnlyWhereItSends: heldPidfd keeps the fd os took from clone only where it can
// send by it. -1, where os holds none, holds nothing and asks no probe. A probe refused as a call
// holds nothing and closes the fd: ENOSYS or EBADF, and EPERM where a signal 0 by the pid is taken
// and the fd's second probe is EPERM again, as where a seccomp filter refuses pidfd_send_signal and
// not kill. A probe answered 0, ESRCH, a leader already ended, any other error, or EPERM where the
// pid's signal 0 is refused too or answered ESRCH, as for a set-user-ID leader that changed its
// ids, keeps it open. The pid is asked only after an EPERM, and the fd a second time only after an
// EPERM the pid's signal 0 takes, whose every answer but EPERM keeps it: ESRCH, a leader that ended
// between the two, and 0, a call no filter refuses. Where heldPidfd holds nothing, the Leader is asLeader's with a nil fd and
// sends by the pid, as TestAKillAfterWaitIsProcessDoneAndSendsNothing's Leader does. The fd is a
// pipe's, and the probe and the pid's signal 0 seams that answer what the row gives.
//
// What it costs when this fails: a Leader holds an fd it cannot send by, so every Kill fails where
// the kernel or a filter refuses pidfd_send_signal; or it drops one it could send by, for a leader
// that has ended or that this process may not signal, and sends by a pid another process may have;
// or a dropped fd stays open.
func TestAPidfdIsHeldOnlyWhereItSends(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name   string
		noFD   bool
		answer error
		byPid  error
		again  error
		held   bool
	}{
		{name: "no fd from clone", noFD: true},
		{name: "answered", held: true},
		{name: "a leader already ended", answer: syscall.ESRCH, held: true},
		{name: "another error", answer: syscall.EINVAL, held: true},
		{name: "refused by seccomp with ENOSYS", answer: syscall.ENOSYS},
		{name: "refused by seccomp with EPERM, kill taken", answer: syscall.EPERM, again: syscall.EPERM},
		{name: "refused with EPERM, the leader ended before the pid's ask", answer: syscall.EPERM, again: syscall.ESRCH, held: true},
		{name: "refused with EPERM, kill taken, the fd sends on the second ask", answer: syscall.EPERM, held: true},
		{name: "a leader this process may not signal", answer: syscall.EPERM, byPid: syscall.EPERM, held: true},
		{name: "refused with EPERM, the leader ended by the pid's ask", answer: syscall.EPERM, byPid: syscall.ESRCH, held: true},
		{name: "no descriptor the call takes", answer: syscall.EBADF},
	}
	for _, row := range rows {
		fd := -1
		if !row.noFD {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			fd, err = syscall.Dup(int(r.Fd()))
			if err := errors.Join(err, r.Close(), w.Close()); err != nil {
				t.Fatal(err)
			}
		}
		var probed *os.File
		probes, pidAsked := 0, false
		got := heldPidfd(fd, func(f *os.File) error {
			probed = f
			probes++
			answer := row.answer
			if probes > 1 {
				answer = row.again
			}
			if answer == nil {
				return nil
			}
			return fmt.Errorf("the probe: %w", answer)
		}, func() error {
			pidAsked = true
			if row.byPid == nil {
				return nil
			}
			return fmt.Errorf("the pid's signal 0: %w", row.byPid)
		})
		if wantAsked := errors.Is(row.answer, syscall.EPERM); pidAsked != wantAsked {
			t.Errorf("%s: the pid's signal 0 asked %v, want %v: only after an EPERM", row.name, pidAsked, wantAsked)
		}
		if wantProbes := 1 + btoi(errors.Is(row.answer, syscall.EPERM) && row.byPid == nil) - btoi(row.noFD); probes != wantProbes {
			t.Errorf("%s: the fd probed %d times, want %d: again only after an EPERM the pid's signal 0 takes", row.name, probes, wantProbes)
		}
		switch {
		case row.noFD:
			if got != nil || probed != nil {
				t.Errorf("%s: heldPidfd gave %v and probed %v, want neither", row.name, got, probed)
			}
		case row.held:
			if got == nil || got != probed {
				t.Errorf("%s: heldPidfd gave %v, want the fd it probed, %v", row.name, got, probed)
			} else if err := got.Close(); err != nil {
				t.Errorf("%s: the fd held is not open: closing it gave %v", row.name, err)
			}
		default:
			if got != nil || probed == nil {
				t.Errorf("%s: heldPidfd gave %v after probing %v, want nil after a probe", row.name, got, probed)
			} else if err := probed.Close(); !errors.Is(err, os.ErrClosed) {
				t.Errorf("%s: the fd dropped was left open: closing it again gave %v, want os.ErrClosed", row.name, err)
			}
		}
	}
}

// btoi is 1 for true and 0 for false.
func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
