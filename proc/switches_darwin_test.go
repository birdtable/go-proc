package proc

import "testing"

// splitRead is whether SwitchesOf reads Voluntary and Involuntary here: macOS counts no split.
const splitRead = false

// runningOffset is the offset of struct proc_taskinfo's int32_t pti_numrunning, two words past its
// pti_csw in <sys/proc_info.h>.
const runningOffset = cswOffset + 8

// sleeping is whether no thread of pid runs or waits for a processor, by its task info.
func sleeping(t *testing.T, pid int) bool {
	t.Helper()
	info, state := taskInfo(pid)
	if state != figureRead {
		t.Fatalf("the task info of process %d was not read: %v", pid, state)
	}
	return info[runningOffset/4] == 0
}
