//go:build !linux && !windows

package proc

import (
	"os"
	"syscall"
)

// clonePidfd holds no pidfd here: only Linux gives one, so the Leader sends by the leader's pid.
func clonePidfd(*process, func(*os.Process, func(uintptr)) error) func() *os.File {
	return func() *os.File { return nil }
}

// sendTo sends s to the leader by its pid through signalPid, mu held and the leader not ended.
func (l *leading) sendTo(s syscall.Signal) error { return signalPid(l.sender, l.p.Pid, s) }
