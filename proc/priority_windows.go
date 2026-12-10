package proc

import (
	"errors"
	"fmt"
	"syscall" //nolint:depguard // arch.ports.23: the SysProcAttr whose CreationFlags carry the class, which package os does not name

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a process's priority class is a creation flag x/sys alone names
)

// lowHere is whether this system starts a PriorityLow run, and lowBySelf whether it does so through
// this binary: Windows gives the class as it makes the program.
const (
	lowHere   = true
	lowBySelf = false
)

// errLowClassBase is a start whose caller's class could not be read, so nothing was started, built
// at init; errLowClass adds the cause.
var errLowClassBase = notHeld{fmt.Errorf("%w: the class of the caller of a PriorityLow run could not be read, so nothing was started: %w", ErrRefused, errors.ErrUnsupported)}

// errLowClass is errLowClassBase with its cause, err.
func errLowClass(err error) error {
	return fmt.Errorf("%w: %w", errLowClassBase, err)
}

// lowClass is the class a PriorityLow program of a caller of class caller is made in: below normal,
// or idle for an idle caller, whom below normal would pass.
func lowClass(caller uint32) uint32 {
	if caller == windows.IDLE_PRIORITY_CLASS {
		return caller
	}
	return windows.BELOW_NORMAL_PRIORITY_CLASS
}

// startAt runs start, the start of cmd, at p. For PriorityLow, the program is made, suspended, in
// lowClass of the caller's class, so it runs no instruction above it, and every process it starts
// is in it too, unless it asks for its own. A caller whose class cannot be read starts nothing.
func startAt(cmd *process, p Priority, _ []string, start func() error) (func() error, error) {
	if p == PriorityLow {
		caller, err := windows.GetPriorityClass(windows.CurrentProcess())
		if err != nil {
			return nil, errLowClass(err)
		}
		if cmd.SysProcAttr == nil {
			cmd.SysProcAttr = &syscall.SysProcAttr{}
		}
		cmd.SysProcAttr.CreationFlags |= lowClass(caller)
	}
	return noReport, start()
}

// idsSet is false: only macOS starts a PriorityLow run through its own binary (lowBySelf), whose
// shim reads its ids.
func idsSet() bool { return false }

// ignoredWord is empty: no shim starts a program here (disclaimed).
func ignoredWord() string { return "" }
