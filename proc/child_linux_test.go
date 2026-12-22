package proc

import (
	"os"
	"strconv"
	"syscall" //nolint:depguard // arch.ports.23: the row reads the signal that ended the leader, which package os does not name
	"testing"
)

// TestAnUnnamedLeaderWithAPidfdIsKilledByItAlone: a running leader whose pidfd is held, its ask
// planted to say no, is ended by SIGKILL and reaped, and nothing is sent by its pid: the kill went by
// the pidfd, which names no other process.
//
// What it costs when this fails: a program Start could not name runs on where it could be ended with
// no doubt whose the pid is, or is killed by a number that may be another's.
func TestAnUnnamedLeaderWithAPidfdIsKilledByItAlone(t *testing.T) {
	t.Parallel()
	c := unnamedLeader(t, "hold-while", strconv.Itoa(os.Getpid()))
	pid := c.Process.Pid
	fd := clonePidfd(c, (*os.Process).WithHandle)()
	if fd == nil {
		_ = signalPid(syscall.Kill, pid, syscall.SIGKILL)
		_ = c.Wait()
		t.Fatal("os lent no pidfd for the leader it started, where CI's Linux gives one")
	}
	signal, all := recorded()
	_ = unnamedEnd{signal: signal, ask: asked(false)}.end(c, fd, none) // the wait's own error, an exit by signal, is read below
	status, ok := c.ProcessState.Sys().(syscall.WaitStatus)
	if !ok || status.Signal() != syscall.SIGKILL || len(*all) != 0 {
		t.Errorf("the leader %d ended as %v, sends by number %v, want SIGKILL and none", pid, c.ProcessState, *all)
	}
}
