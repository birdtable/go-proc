//go:build linux || darwin || dragonfly || freebsd || netbsd || openbsd

// The systems whose exitWaits is true: exited_linux.go and exited_bsd.go. On the rest Wait reaps
// and then marks, as an *os.Process does there, so this row has nothing to hold.

package proc

import (
	"errors"
	"fmt"
	"os"
	"strings"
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
