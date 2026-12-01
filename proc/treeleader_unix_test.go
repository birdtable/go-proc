//go:build unix

package proc

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// TestAKillAfterWaitIsProcessDoneAndSendsNothing: once Wait has reaped the leader, Kill, and a
// Signal of any signal, is os.ErrProcessDone, as an *os.Process answers, and signalPid is never
// called: the sender the leader sends by records no call. The row calls kill and send, which Kill
// and Signal are, as no test on Unix calls a function named Kill or Signal.
//
// What it costs when this fails: a caller's Kill after Wait signals a pid the kernel may have given
// to another process since the reap.
func TestAKillAfterWaitIsProcessDoneAndSendsNothing(t *testing.T) {
	t.Parallel()
	l, sends := recordedLeader(t, "exit-code", "0")
	state, err := l.Wait()
	if err != nil || state.ExitCode() != 0 {
		t.Fatalf("Wait gave %v and %v, want exit code 0", state, err)
	}
	if err := l.kill(); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("Kill after Wait is %v, want os.ErrProcessDone", err)
	}
	if err := l.send(syscall.SIGTERM); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("Signal(SIGTERM) after Wait is %v, want os.ErrProcessDone", err)
	}
	if n, _ := sends.read(); n != 0 {
		t.Errorf("Kill and Signal after Wait sent %d signals, want none", n)
	}
}

// TestAKillRacingWaitSendsNothingAfterTheReap: Kill, or a Signal, and Wait run together, many
// rounds, and no signal goes out after the reap. Each round's sender asks first whether the leader's
// pid is still held, by a signal 0, which the kernel answers ESRCH only once the pid is reaped, and
// records a send it finds so. In half the rounds the sends are Kill, which ends the leader; in the
// other half signal 0, so the leader exits by itself as they go on, through its exit and its reap.
//
// What it costs when this fails: a Kill that runs as Wait reaps the leader signals a pid the kernel
// may give to another process in that instant, and kills it.
func TestAKillRacingWaitSendsNothingAfterTheReap(t *testing.T) {
	t.Parallel()
	const rounds = 100
	for round := range rounds {
		kill := round%2 == 0
		mode, args := "exit-code", []string{"0"}
		if kill {
			mode, args = "hold", nil
		}
		l, sends := recordedLeader(t, mode, args...)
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
		_, waitErr := l.Wait()
		if err := <-done; err != nil || waitErr != nil {
			t.Fatalf("round %d: the sends ended with %v and Wait with %v, want os.ErrProcessDone and nil", round, err, waitErr)
		}
		if n, late := sends.read(); len(late) > 0 {
			t.Fatalf("round %d: of %d sends, these went out after the leader was reaped: %v", round, n, late)
		}
	}
}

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
	if !exitWaits {
		t.Skip("this system has no exit wait that leaves the pid held, so Wait reaps and then marks, as an *os.Process does here")
	}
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

// probe is signal 0, which checks a pid and sends nothing.
const probe syscall.Signal = 0

// sendLog is what a recorded leader's sender saw: how many sends, and those it found after the reap.
type sendLog struct {
	mu   sync.Mutex
	n    int
	late []string
}

func (s *sendLog) read() (int, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n, s.late
}

// recordedLeader starts the test binary in the helper mode given, and gives its Leader, whose sender
// records each send in the log given with it.
func recordedLeader(t *testing.T, mode string, args ...string) (*Leader, *sendLog) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := &process{Path: exe, Args: append([]string{exe, helperMode + mode}, args...)}
	if err := startTestProcess(c); err != nil {
		t.Fatal(err)
	}
	l := asLeader(c.Process)
	log := &sendLog{}
	l.sender = func(pid int, sig syscall.Signal) error {
		log.mu.Lock()
		log.n++
		log.mu.Unlock()
		if err := signalPid(syscall.Kill, pid, probe); errors.Is(err, syscall.ESRCH) {
			log.mu.Lock()
			log.late = append(log.late, fmt.Sprintf("%v to %d", sig, pid))
			log.mu.Unlock()
			return err
		}
		return signalPid(syscall.Kill, pid, sig)
	}
	t.Cleanup(func() {
		_ = l.kill()
		_, _ = l.Wait()
	})
	return l, log
}
