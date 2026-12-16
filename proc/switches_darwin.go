package proc

import (
	"fmt"
	"os"
)

// switchesHere is whether SwitchesOf reads this system.
const switchesHere = true

// switchesOf is pid's switches: Total alone, pti_csw of its struct proc_taskinfo (taskInfo).
func switchesOf(pid int) (Switches, error) {
	info, state := taskInfo(pid)
	switch state {
	case figureGone:
		return Switches{}, errNoProcess
	case figureUnread:
		return Switches{}, fmt.Errorf("proc: macOS gave no task info for process %d, as it gives none of another user's process to a caller not root, nor of one ended and not yet reaped: %w", pid, os.ErrPermission)
	case figureRead:
	}
	csw := info[cswOffset/4]
	if csw < 0 {
		return Switches{}, fmt.Errorf("proc: macOS gave process %d a negative count of context switches, %d", pid, csw)
	}
	return Switches{Total: uint64(csw), TotalRead: true}, nil
}
