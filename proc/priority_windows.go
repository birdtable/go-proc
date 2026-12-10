package proc

import (
	"syscall" //nolint:depguard // arch.ports.23: the SysProcAttr whose CreationFlags carry the class, which package os does not name

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a process's priority class is a creation flag x/sys alone names
)

// lowHere is whether this system starts a PriorityLow run, and lowBySelf whether it does so through
// this binary: Windows gives the class as it makes the program.
const (
	lowHere   = true
	lowBySelf = false
)

// startAt runs start, the start of cmd, at p. For PriorityLow, the program is made, suspended, in
// BELOW_NORMAL_PRIORITY_CLASS, so it runs no instruction at the caller's class, and every process it
// starts is below normal too, unless it asks for its own.
func startAt(cmd *process, p Priority, start func() error) error {
	if p == PriorityLow {
		if cmd.SysProcAttr == nil {
			cmd.SysProcAttr = &syscall.SysProcAttr{}
		}
		cmd.SysProcAttr.CreationFlags |= windows.BELOW_NORMAL_PRIORITY_CLASS
	}
	return start()
}
