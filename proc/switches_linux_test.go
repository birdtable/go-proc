package proc

import (
	"strings"
	"testing"
)

// TestStatusSwitchesReadsBothLinesAndRefusesAStatusMissingOne: statusSwitches gives the two counts
// of a status that has both lines, in either order among the others; a status missing either line,
// or with a count that is not a number, is an error with two zeros, never a 0 for the missing one.
//
// What it costs when this fails: a thread whose status lacks a line, on a kernel that does not print
// it, reads as one that never switched, and the process's sum is short by it.
func TestStatusSwitchesReadsBothLinesAndRefusesAStatusMissingOne(t *testing.T) {
	t.Parallel()
	const both = "Name:\tx\nnonvoluntary_ctxt_switches:\t7\nState:\tS (sleeping)\nvoluntary_ctxt_switches:\t1234\n"
	if v, n, err := statusSwitches(both); err != nil || v != 1234 || n != 7 {
		t.Errorf("statusSwitches(both lines) = %d, %d, %v, want 1234, 7 and no error", v, n, err)
	}
	for name, status := range map[string]string{
		"no voluntary":    "Name:\tx\nnonvoluntary_ctxt_switches:\t7\n",
		"no nonvoluntary": "Name:\tx\nvoluntary_ctxt_switches:\t7\n",
		"none":            "Name:\tx\n",
		"not a number":    strings.Replace(both, "1234", "12a4", 1),
		"negative":        strings.Replace(both, "1234", "-1", 1),
	} {
		if v, n, err := statusSwitches(status); err == nil || v != 0 || n != 0 {
			t.Errorf("statusSwitches(%s) = %d, %d, %v, want 0, 0 and an error", name, v, n, err)
		}
	}
}

// splitRead is whether SwitchesOf reads Voluntary and Involuntary here: Linux counts each.
const splitRead = true
