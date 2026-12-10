package proc

import (
	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a process's priority class is read by GetPriorityClass, which x/sys alone calls
)

// ownPriority is this process's priority class.
func ownPriority() (int, error) {
	class, err := windows.GetPriorityClass(windows.CurrentProcess())
	return int(class), err
}

// lowPriority is the class a PriorityLow program is given, whatever its caller's.
func lowPriority(int) int { return windows.BELOW_NORMAL_PRIORITY_CLASS }
