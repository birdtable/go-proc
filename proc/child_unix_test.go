//go:build linux || darwin

package proc

import (
	"errors"
	"os"
	"slices"
	"strconv"
	"syscall" //nolint:depguard // arch.ports.23: the rows plant and read kill's own errors and signals, which package os does not name
	"testing"
	"time"
)

// sent is one send a planted sender recorded: the number it would have gone to, below 0 a group's.
type sent struct {
	pid int
	sig syscall.Signal
}

// recorded is a sender that sends nothing and records each send in the slice given with it. Its first
// kill of a group is answered as one that reached it, and each later one as a group gone, which ends
// macOS's kills again.
func recorded() (func(int, syscall.Signal) error, *[]sent) {
	var all []sent
	return func(pid int, sig syscall.Signal) error {
		again := pid < 0 && slices.Contains(all, sent{pid, sig})
		all = append(all, sent{pid, sig})
		if again {
			return syscall.ESRCH
		}
		return nil
	}, &all
}

// asked is an ask that answers each of answers in turn, and the last of them from then on.
func asked(answers ...bool) func(int) (bool, error) {
	n := 0
	return func(int) (bool, error) {
		a := answers[min(n, len(answers)-1)]
		n++
		return a, nil
	}
}

// unnamedLeader starts the helper mode with args as a leader that is not named, and leaves its reap
// to the row.
func unnamedLeader(t *testing.T, mode string, args ...string) *process {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := &process{Path: exe, Args: append([]string{exe, helperMode + mode}, args...), SysProcAttr: &syscall.SysProcAttr{Setpgid: true}}
	if err := startTestProcess(c); err != nil {
		t.Fatal(err)
	}
	return c
}

// none lets no reaper go, as there is none.
func none() error { return nil }

// TestStillChildIsYesUntilTheChildIsReaped: a child of this process is asked after while it runs, once
// it has exited and is not reaped, and once it is reaped: yes, yes, no.
//
// What it costs when this fails: a yes for a reaped child sends SIGKILL to a pid, and a group, that
// may be another process's; a no for one not reaped leaves a program Start could not name running.
func TestStillChildIsYesUntilTheChildIsReaped(t *testing.T) {
	t.Parallel()
	c := unnamedLeader(t, "hold-while", strconv.Itoa(os.Getpid()))
	pid := c.Process.Pid
	running, errRunning := stillChild(pid)
	if err := signalPid(syscall.Kill, pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if err := exited(pid); err != nil {
		t.Fatal(err)
	}
	unreaped, errUnreaped := stillChild(pid)
	_ = c.Wait()
	reaped, errReaped := stillChild(pid)
	if err := errors.Join(errRunning, errUnreaped, errReaped); err != nil || !running || !unreaped || reaped {
		t.Errorf("a child running, exited and reaped is still a child: %t, %t, %t, %v; want true, true, false and no error", running, unreaped, reaped, err)
	}
}

// TestAnUnnamedLeadersGroupIsKilledWhileItsPidIsHeld: a leader that has exited and is not reaped, whose
// pid is so still its own, is ended with SIGCHLD not ignored: SIGKILL goes to its group first, and to
// it by itself last. The sends are recorded and none is made.
//
// What it costs when this fails: what a program Start could not name had started runs on with no id
// to end it by, where it could have been ended.
func TestAnUnnamedLeadersGroupIsKilledWhileItsPidIsHeld(t *testing.T) {
	t.Parallel()
	c := unnamedLeader(t, "exit-code", "0")
	pid := c.Process.Pid
	if err := exited(pid); err != nil {
		t.Fatal(err)
	}
	signal, all := recorded()
	err := unnamedEnd{signal: signal, ask: stillChild, pause: func() {}}.end(c, nil, none)
	if n := len(*all); err != nil || n < 2 || (*all)[0] != (sent{-pid, syscall.SIGKILL}) || (*all)[n-1] != (sent{pid, syscall.SIGKILL}) {
		t.Errorf("ending the leader %d, exited and unreaped: %v, sends %v, want no error, its group killed first and it by itself last", pid, err, *all)
	}
}

// TestAnUnnamedLeaderIsSentNothingOnceItsPidIsFree: the ask is planted. One that says yes and then no
// has one send, the group's, and one that says no at once has none; the leader, exited by itself, is
// reaped with no error in both.
//
// What it costs when this fails: a pid freed between two sends is killed, whichever process has it.
func TestAnUnnamedLeaderIsSentNothingOnceItsPidIsFree(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		answers []bool
		groups  int
	}{
		{"yes then no", []bool{true, false}, 1},
		{"no at once", []bool{false}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			l := unnamedLeader(t, "exit-code", "0")
			want := slices.Repeat([]sent{{-l.Process.Pid, syscall.SIGKILL}}, c.groups)
			signal, all := recorded()
			if err := (unnamedEnd{signal: signal, ask: asked(c.answers...), pause: func() {}}).end(l, nil, none); err != nil || !slices.Equal(*all, want) {
				t.Errorf("ending the leader: %v, sends %v, want no error and %v", err, *all, want)
			}
		})
	}
}

// TestAnUnnamedLeaderThatCannotBeAskedAfterIsLeftAndNotWaitedFor: an ask that fails, planted, of a
// leader that runs on: nothing is sent by its pid, the reaper is let go, and the end returns, the
// leader still running, with the ask's error and errUnnamedRuns. This test then kills the leader, and
// waits until the end's goroutine has reaped it.
//
// What it costs when this fails: Start never returns, waiting for a program nothing ended; or sends
// SIGKILL by a pid it could not tell to be the program's.
func TestAnUnnamedLeaderThatCannotBeAskedAfterIsLeftAndNotWaitedFor(t *testing.T) {
	t.Parallel()
	c := unnamedLeader(t, "hold-while", strconv.Itoa(os.Getpid()))
	pid := c.Process.Pid
	// The leader holds until this kill, so it is not reaped before it and the pid is its own.
	t.Cleanup(func() {
		if err := signalPid(syscall.Kill, pid, syscall.SIGKILL); err != nil {
			t.Errorf("killing the leader %d this test started: %v", pid, err)
			return
		}
		if err := reapedElsewhere(pid); err != nil {
			t.Error(err)
		}
	})
	signal, all := recorded()
	let := 0
	done := make(chan error, 1)
	go func() {
		done <- unnamedEnd{signal: signal, ask: func(int) (bool, error) { return false, syscall.EPERM }, pause: func() {}}.end(c, nil, func() error { let++; return nil })
	}()
	select {
	case err := <-done:
		if !errors.Is(err, syscall.EPERM) || !errors.Is(err, errUnnamedRuns) || len(*all) != 0 || let != 1 {
			t.Errorf("ending a leader that cannot be asked after: %v, sends %v, its reaper let go %d times; want the ask's error, errUnnamedRuns, no send and once", err, *all, let)
		}
	case <-time.After(goneWithin):
		t.Fatalf("the end has not returned %v after it began, its leader running and sent nothing", goneWithin)
	}
}

// TestALeaderReapedBeforeItIsNamedIsSentNothing: a helper that ignores SIGCHLD starts a program that
// exits at once, by Start's own way and by Foreground's, and waits, before the tree is named, until the
// kernel has reaped it. The start is an error with no tree, and nothing was sent by the pid, to it or
// to its group. The helper's sender records and sends nothing.
//
// What it costs when this fails: Start and Foreground, in a caller that ignores SIGCHLD, kill whichever
// process or group has taken the pid of a program that exited at once.
func TestALeaderReapedBeforeItIsNamedIsSentNothing(t *testing.T) {
	t.Parallel()
	for _, by := range []string{"start", "foreground"} {
		t.Run(by, func(t *testing.T) {
			t.Parallel()
			res, err := Run(t.Context(), helperCmd(t, "unnamed-ignored", by))
			if want := "sends 0 failed true\n"; err != nil || string(res.Stdout) != want {
				t.Errorf("a leader the kernel reaped before it was named, in a helper: %v, stdout %q, stderr %q, want %q", err, res.Stdout, res.Stderr, want)
			}
		})
	}
}
