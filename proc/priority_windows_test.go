package proc

import (
	"fmt"
	"strconv"
	"testing"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a process's priority class is read by GetPriorityClass, which x/sys alone calls
)

// ownPriority is this process's priority class.
func ownPriority() (int, error) {
	class, err := windows.GetPriorityClass(windows.CurrentProcess())
	return int(class), err
}

// lowPriority is the class a PriorityLow program of a caller of class caller is given: below
// normal, or idle for an idle caller.
func lowPriority(caller int) int {
	if caller == windows.IDLE_PRIORITY_CLASS {
		return caller
	}
	return windows.BELOW_NORMAL_PRIORITY_CLASS
}

// ordinaryPriority is the system's ordinary priority, as ownPriority reads it, and resetRaises
// whether a PriorityReset start gives it to a tree of a caller below it: here it does, by the class
// the leader is made in. lowestPriority is the lowest class, which any caller may set on itself.
const (
	ordinaryPriority = windows.NORMAL_PRIORITY_CLASS
	resetRaises      = true
	lowestPriority   = windows.IDLE_PRIORITY_CLASS
)

// setOwnPriority sets this process's priority class to class.
func setOwnPriority(class int) error {
	if err := windows.SetPriorityClass(windows.CurrentProcess(), uint32(class)); err != nil {
		return fmt.Errorf("SetPriorityClass: %w", err)
	}
	return nil
}

// TestALowStartIsBelowNormalAndNeverAboveAnIdleCaller: a PriorityLow run made by a caller of normal
// class gives its program and the program's child BELOW_NORMAL_PRIORITY_CLASS, and one made by an
// idle caller gives them IDLE_PRIORITY_CLASS, each read back from inside. The caller is a helper
// that sets its own class first, so the row holds whatever class the test itself runs at: a caller
// already below normal passes its class to a child that is given none.
//
// What it costs when this fails: a background run is made at its caller's normal class, which a
// test binary run below normal would never see, as every child inherits that class whatever Run
// asks; or an idle caller's run is raised to below normal, above the caller that asked to lower it.
func TestALowStartIsBelowNormalAndNeverAboveAnIdleCaller(t *testing.T) {
	t.Parallel()
	for caller, want := range map[int]int{windows.NORMAL_PRIORITY_CLASS: windows.BELOW_NORMAL_PRIORITY_CLASS, windows.IDLE_PRIORITY_CLASS: windows.IDLE_PRIORITY_CLASS} {
		from := strconv.Itoa(caller)
		// A run, then a Foreground (Fore.Priority), each made by the caller.
		for _, c := range []Cmd{helperCmd(t, "priority-from", from), helperCmd(t, "fore-priority", strconv.Itoa(int(PriorityLow)), from)} {
			res, err := Run(t.Context(), c)
			if line := fmt.Sprintf("self %d\nchild %d\n", want, want); err != nil || res.Code != 0 || string(res.Stdout) != line {
				t.Errorf("a PriorityLow start by %s from a caller of class %#x: %v, Code %d, stdout %q, stderr %q; want %q", c.Args[0], caller, err, res.Code, res.Stdout, res.Stderr, line)
			}
		}
	}
}
