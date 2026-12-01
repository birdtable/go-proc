//go:build linux || darwin || dragonfly || freebsd || netbsd || openbsd

// The systems whose exitWaits is true: exited_linux.go and exited_bsd.go. On the rest Wait reaps
// and then marks, as an *os.Process does there, so this row has nothing to hold.

package proc

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
)

// TestAWaitThatCannotWaitUnreapedReapsNothing: where waiting for the leader's exit with its pid
// held fails, as a kqueue at the descriptor limit fails on macOS, Wait gives that error and reaps
// nothing, so a Kill or Signal racing it sends nothing after a reap, and a second Wait, whose exit
// wait works, reaps the leader. The exit wait is a seam that fails at its first call; the rounds
// and the sends are TestAKillRacingWaitSendsNothingAfterTheReap's.
//
// What it costs when this fails: a caller short of descriptors, which is when a caller kills, has
// Wait reap the leader unmarked, and a Kill in that instant signals a pid the kernel may have given
// to another process.
func TestAWaitThatCannotWaitUnreapedReapsNothing(t *testing.T) {
	t.Parallel()
	const rounds = 100
	failed := errors.New("the exit wait failed, as a kqueue at the descriptor limit does")
	for round := range rounds {
		kill := round%2 == 0
		mode, args := "exit-code", []string{"0"}
		if kill {
			mode, args = "hold", nil
		}
		l, sends := recordedLeader(t, mode, args...)
		waits := 0
		l.exitOf = func(pid int) error {
			if waits++; waits == 1 {
				return failed
			}
			return exited(pid)
		}
		done := make(chan error, 1)
		go func() {
			for {
				var err error
				if kill {
					err = l.kill()
				} else {
					err = l.send(probe)
				}
				if err != nil {
					if errors.Is(err, os.ErrProcessDone) {
						err = nil
					}
					done <- err
					return
				}
			}
		}()
		_, first := l.Wait()
		state, second := l.Wait()
		sendErr := <-done
		var wrong []string
		if n, late := sends.read(); len(late) > 0 {
			wrong = append(wrong, fmt.Sprintf("of %d sends, these went out after the leader was reaped: %v", n, late))
		}
		if !errors.Is(first, failed) {
			wrong = append(wrong, fmt.Sprintf("the first Wait gave %v, want the exit wait's error", first))
		}
		if second != nil || state == nil {
			wrong = append(wrong, fmt.Sprintf("the second Wait gave %v and %v, want the leader reaped", state, second))
		}
		if sendErr != nil {
			wrong = append(wrong, fmt.Sprintf("the sends ended with %v, want os.ErrProcessDone", sendErr))
		}
		if len(wrong) > 0 {
			t.Fatalf("round %d: %s", round, strings.Join(wrong, "; "))
		}
	}
}

// TestAWaitThatFindsTheLeaderReapedElsewhereEndsIt: where the exit wait answers ECHILD, as Linux's
// waitid does for a child reaped by another wait in this process or with SIGCHLD ignored, the
// leader's pid may be another process's by then. Wait gives an error saying so, a Kill after it is
// os.ErrProcessDone and sends nothing, and a second Wait gives the same error. The exit wait is a
// seam that answers ECHILD; the leader itself is held, killed by signalPid at the end, and reaped
// by p.
//
// What it costs when this fails: a Kill or Signal after such a Wait goes to a pid the kernel may
// have given to another process.
func TestAWaitThatFindsTheLeaderReapedElsewhereEndsIt(t *testing.T) {
	t.Parallel()
	l, sends := recordedLeader(t, "hold")
	t.Cleanup(func() {
		_ = signalPid(syscall.Kill, l.p.Pid, syscall.SIGKILL)
		_, _ = l.p.Wait()
	})
	l.exitOf = func(pid int) error { return fmt.Errorf("waiting for process %d to exit: %w", pid, syscall.ECHILD) }
	_, first := l.Wait()
	killErr := l.kill()
	_, second := l.Wait()
	var wrong []string
	if !errors.Is(first, syscall.ECHILD) || !strings.Contains(fmt.Sprint(first), "reaped elsewhere") {
		wrong = append(wrong, fmt.Sprintf("the first Wait gave %v, want an error saying the leader was reaped elsewhere", first))
	}
	if !errors.Is(killErr, os.ErrProcessDone) {
		wrong = append(wrong, fmt.Sprintf("the Kill after it gave %v, want os.ErrProcessDone", killErr))
	}
	if n, _ := sends.read(); n != 0 {
		wrong = append(wrong, fmt.Sprintf("%d sends went out after the Wait, want none", n))
	}
	if fmt.Sprint(second) != fmt.Sprint(first) {
		wrong = append(wrong, fmt.Sprintf("the second Wait gave %v, want the first's error", second))
	}
	if len(wrong) > 0 {
		t.Fatal(strings.Join(wrong, "; "))
	}
}

// TestTwoWaitsRacingAReapSendNothing: two Waits of one Leader, where the first's exit wait asks only
// after the second has reaped the leader, as Leader.Wait's doc names: the second gives the leader's
// state, and the first, and a Wait after it, the reaped-elsewhere error, wrapping syscall.ECHILD,
// though this Leader reaped the leader; a Kill after them is os.ErrProcessDone, and no signal goes
// out. The first Wait's exit wait is a seam that holds until the second has returned, then asks the
// system's own.
//
// What it costs when this fails: the race the doc names sends a signal, or gives an error the doc
// does not name.
func TestTwoWaitsRacingAReapSendNothing(t *testing.T) {
	t.Parallel()
	l, sends := recordedLeader(t, "exit-code", "0")
	entered, reaped := make(chan struct{}), make(chan struct{})
	calls := 0
	l.exitOf = func(pid int) error {
		if calls++; calls == 1 {
			close(entered)
			<-reaped
		}
		return exited(pid)
	}
	firstDone := make(chan error, 1)
	go func() {
		_, err := l.Wait()
		firstDone <- err
	}()
	<-entered
	state, secondErr := l.Wait()
	close(reaped)
	firstErr := <-firstDone
	_, thirdErr := l.Wait()
	killErr := l.kill()
	var wrong []string
	if secondErr != nil || state == nil || state.ExitCode() != 0 {
		wrong = append(wrong, fmt.Sprintf("the Wait that reaped gave %v and %v, want exit code 0", state, secondErr))
	}
	if !errors.Is(firstErr, syscall.ECHILD) || !strings.Contains(fmt.Sprint(firstErr), "reaped elsewhere") {
		wrong = append(wrong, fmt.Sprintf("the Wait that raced it gave %v, want the reaped-elsewhere error the doc names", firstErr))
	}
	if fmt.Sprint(thirdErr) != fmt.Sprint(firstErr) {
		wrong = append(wrong, fmt.Sprintf("the Wait after them gave %v, want the racing Wait's error", thirdErr))
	}
	if !errors.Is(killErr, os.ErrProcessDone) {
		wrong = append(wrong, fmt.Sprintf("the Kill after them gave %v, want os.ErrProcessDone", killErr))
	}
	if n, _ := sends.read(); n != 0 {
		wrong = append(wrong, fmt.Sprintf("%d sends went out, want none", n))
	}
	if len(wrong) > 0 {
		t.Fatal(strings.Join(wrong, "; "))
	}
}

// TestALeaderReapedElsewhereGivesOneErrorOnEveryUnix: a leader reaped by another wait in this
// process, here a Wait4 of its pid, before the Leader's Wait, is found so by the real exit wait of
// each system: Linux's waitid answers ECHILD, and a kqueue on macOS and the BSDs finds no process
// and reads it as exited, so there p's reap answers ECHILD. Wait gives the one error on both, saying
// the leader was reaped elsewhere and wrapping syscall.ECHILD, a Kill after it is os.ErrProcessDone
// and sends nothing, and a second Wait gives the same error.
//
// What it costs when this fails: on macOS a Wait gives os's own ECHILD error, which does not say the
// leader was reaped elsewhere, and a second Wait gives os's answer again, though the docs say every
// Unix gives the one error.
func TestALeaderReapedElsewhereGivesOneErrorOnEveryUnix(t *testing.T) {
	t.Parallel()
	l, sends := recordedLeader(t, "exit-code", "0")
	var ws syscall.WaitStatus
	if _, err := syscall.Wait4(l.p.Pid, &ws, 0, nil); err != nil {
		t.Fatalf("reaping the leader elsewhere: %v", err)
	}
	_, first := l.Wait()
	killErr := l.kill()
	_, second := l.Wait()
	var wrong []string
	if !errors.Is(first, syscall.ECHILD) || !strings.Contains(fmt.Sprint(first), "reaped elsewhere") {
		wrong = append(wrong, fmt.Sprintf("the first Wait gave %v, want an error saying the leader was reaped elsewhere, wrapping ECHILD", first))
	}
	if !errors.Is(killErr, os.ErrProcessDone) {
		wrong = append(wrong, fmt.Sprintf("the Kill after it gave %v, want os.ErrProcessDone", killErr))
	}
	if n, _ := sends.read(); n != 0 {
		wrong = append(wrong, fmt.Sprintf("%d sends went out after the Wait, want none", n))
	}
	if fmt.Sprint(second) != fmt.Sprint(first) {
		wrong = append(wrong, fmt.Sprintf("the second Wait gave %v, want the first's error", second))
	}
	if len(wrong) > 0 {
		t.Fatal(strings.Join(wrong, "; "))
	}
}
