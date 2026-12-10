package proc

import (
	"context"
	"fmt"
	"os"
	"strconv"
)

// priorityModes runs the helper modes of the Priority rows, and says whether mode and args are one:
//
//   - priority: writes "self ", its own priority (ownPriority) and a newline, then starts
//     priority-child with this helper's stdout, waits for it, and exits 0.
//   - priority-child: writes "child ", its own priority and a newline, and exits 0.
//   - priority-from <p>: sets its own priority to p (setOwnPriority), runs priority through Run at
//     PriorityLow, writes what it wrote to stdout, and exits 0.
func priorityModes(mode string, args []string) (int, bool) {
	if mode == "priority-from" && len(args) == 1 {
		return priorityFrom(args[0]), true
	}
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

// priorityFrom is the priority-from helper of from.
func priorityFrom(from string) int {
	p, err := strconv.Atoi(from)
	if err != nil {
		return wrote(0, err)
	}
	if err := setOwnPriority(p); err != nil {
		return wrote(0, err)
	}
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	res, err := Run(context.Background(), Cmd{Path: exe, Args: []string{helperMode + "priority"}, Env: Bare("GORACE"), Timeout: longEnough, MaxOutput: 1 << 20, Priority: PriorityLow})
	if err != nil {
		return wrote(0, err)
	}
	if res.Code != 0 {
		return wrote(0, fmt.Errorf("the priority helper exited %d: %s", res.Code, res.Stderr))
	}
	return wrote(os.Stdout.Write(res.Stdout))
}

// priorityLine writes who, this process's priority and a newline to stdout.
func priorityLine(who string) int {
	p, err := ownPriority()
	if err != nil {
		return wrote(0, err)
	}
	return wrote(fmt.Fprintf(os.Stdout, "%s %d\n", who, p))
}
