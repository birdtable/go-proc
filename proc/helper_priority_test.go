package proc

import (
	"fmt"
	"os"
)

// priorityModes runs the helper modes of the Priority rows, and says whether mode and args are one:
//
//   - priority: writes "self ", its own priority (ownPriority) and a newline, then starts
//     priority-child with this helper's stdout, waits for it, and exits 0.
//   - priority-child: writes "child ", its own priority and a newline, and exits 0.
func priorityModes(mode string, args []string) (int, bool) {
	if len(args) != 0 {
		return 0, false
	}
	switch mode {
	case "priority":
		if code := priorityLine("self"); code != 0 {
			return code, true
		}
		child, err := helping("priority-child")
		if err != nil {
			return wrote(0, err), true
		}
		return wrote(0, child.Wait()), true
	case "priority-child":
		return priorityLine("child"), true
	}
	return 0, false
}

// priorityLine writes who, this process's priority and a newline to stdout.
func priorityLine(who string) int {
	p, err := ownPriority()
	if err != nil {
		return wrote(0, err)
	}
	return wrote(fmt.Fprintf(os.Stdout, "%s %d\n", who, p))
}
