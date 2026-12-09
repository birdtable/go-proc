package proc

import (
	"fmt"
	"os"
	"strconv"
	"testing"
)

// pastCap is the size of the argv-past-cap helper's argument area: 1 MiB and a page, in arguments of
// 1023 bytes each ended by a NUL, so the area is past Cmdlines' byte cap and far below its count of
// arguments.
const pastCap = 1<<20 + 1<<12

// TestCmdlinesLeavesOutACmdlinePastItsCap: a helper whose argument area, set by
// prctl(PR_SET_MM, PR_SET_MM_MAP) with no capability, is more than 1 MiB is left out of Cmdlines,
// which returns, and holds this process. The helper's cmdline is read first and must be past the
// cap, so a kernel that refuses the call fails the row, saying so, rather than passing it unread.
//
// What it costs when this fails: any process of any user that /proc lets this one read makes
// Cmdlines read all its argument area, however large, into the caller's memory, and split it.
func TestCmdlinesLeavesOutACmdlinePastItsCap(t *testing.T) {
	t.Parallel()
	var size int
	var list []Cmdline
	var listErr error
	res, _, err := onPid(t, helperCmd(t, "argv-past-cap"), func(pid int) error {
		defer endHelper(pid)
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
		if err != nil {
			return fmt.Errorf("the helper's cmdline: %w", err)
		}
		if size = len(b); size <= 1<<20 {
			return fmt.Errorf("the helper's cmdline is %d bytes, not past the cap: the kernel refused PR_SET_MM_MAP", size)
		}
		list, listErr = Cmdlines()
		for i := range list {
			if list[i].Pid == pid {
				return fmt.Errorf("Cmdlines holds the helper %d, %d arguments in %d bytes; want it left out", pid, len(list[i].Argv), size)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("%v; the helper wrote %q", err, res.Stderr)
	}
	if listErr != nil {
		t.Errorf("Cmdlines beside a cmdline past the cap: %v, want the list", listErr)
	}
	if !holds(list, os.Getpid()) {
		t.Errorf("Cmdlines beside a cmdline past the cap holds %d entries, not this process %d", len(list), os.Getpid())
	}
}

// holds is whether list has an entry for pid.
func holds(list []Cmdline, pid int) bool {
	for i := range list {
		if list[i].Pid == pid {
			return true
		}
	}
	return false
}
