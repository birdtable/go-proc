package proc

import (
	"errors"
	"fmt"
	"math"
)

// Switches is how many times the system switched a process's threads off a CPU, from its start, as
// SwitchesOf reads it. A figure the system does not count is 0 with its Read false: read that
// first, since no figure stands in for one the system does not give.
//
// On Linux every figure is read: Voluntary is the switches a thread made by waiting, as on a sleep,
// a lock or a read, and Involuntary those the scheduler made by taking the CPU from a thread that
// could still run; Total is their sum. Each is summed over the process's living threads, from each
// one's status below /proc/<pid>/task, since /proc/<pid>/status counts its first thread alone: a
// thread that has ended takes its switches with it, so a later read can give less.
//
// On macOS Total alone is read, from proc_pidinfo's PROC_PIDTASKINFO (pti_csw): the threads that
// have ended included, and at most math.MaxInt32, where macOS stops counting. macOS does not split
// it.
//
// On Windows Total alone is read: the sum of each living thread's switches, from
// NtQuerySystemInformation's SystemProcessInformation. A thread that has ended takes its switches
// with it, so a later read can give less. Windows does not split it.
type Switches struct {
	Voluntary       uint64
	VoluntaryRead   bool
	Involuntary     uint64
	InvoluntaryRead bool
	Total           uint64
	TotalRead       bool
}

// SwitchesOf reads process pid's context switches, as Switches says for each system: a figure read
// twice, over a window, tells how often its threads waited and woke in it. A pid no process has is
// ErrNoProcess. A process whose figures the system refuses, as macOS refuses another user's to a
// caller not root, is an error wrapping os.ErrPermission, never a zero Switches. On a system
// SwitchesOf does not read it is an error wrapping errors.ErrUnsupported.
func SwitchesOf(pid int) (Switches, error) {
	switch {
	case !switchesHere:
		return Switches{}, errNoSwitches
	case pid < 1 || pid > math.MaxInt32:
		return Switches{}, errNoProcess
	}
	return switchesOf(pid)
}

// errNoSwitches is SwitchesOf on a system it does not read.
var errNoSwitches = fmt.Errorf("proc: no process's context switches are read on this system: %w", errors.ErrUnsupported)
