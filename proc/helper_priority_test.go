package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
)

// priorityModes runs the helper modes of the Priority rows, and says whether mode and args are one:
//
//   - priority: writes "self ", its own priority (ownPriority) and a newline, then starts
//     priority-child with this helper's stdout, waits for it, and exits 0.
//   - priority-child: writes "child ", its own priority and a newline, and exits 0.
//   - priority-from <p>: sets its own priority to p (setOwnPriority), runs priority through Run at
//     PriorityLow, writes what it wrote to stdout, and exits 0.
//   - priority-tree <p> <own>: sets its own priority to own (setOwnPriority), starts priority by
//     Start with Detached.Priority p and this helper's stdout, waits for its leader, and exits 0; a
//     start refused with ErrRefused and ErrNotHeld writes "refused" and a newline, and exits 0.
//   - priority-refused: writes "ids " and whether its effective ids are not its real ones (idsSet),
//     runs priority through Run and through Foreground at PriorityLow, writes "run " and "fore ",
//     each with whether its error is errLowSetID and its Code, each on a line of its own, and exits 0.
//   - disclaim-refused: writes "ids " as priority-refused does, runs priority-child through Run with
//     Disclaim, writes whether its error matches ErrRefused, ErrNotHeld and errors.ErrUnsupported, and
//     its Code, on a line of its own, and exits 0.
func priorityModes(mode string, args []string) (int, bool) {
	if mode == "priority-from" && len(args) == 1 {
		return priorityFrom(args[0]), true
	}
	if mode == "priority-tree" && len(args) == 2 {
		return priorityTree(args[0], args[1]), true
	}
	if len(args) != 0 {
		return 0, false
	}
	switch mode {
	case "priority-refused":
		exe, err := os.Executable()
		if err != nil {
			return wrote(0, err), true
		}
		args := []string{helperMode + "priority"}
		run, errR := Run(context.Background(), Cmd{Path: exe, Args: args, Env: Bare("GORACE"), Timeout: longEnough, MaxOutput: 1 << 20, Priority: PriorityLow})
		fore, errF := Foreground(context.Background(), Fore{Path: exe, Args: args, Env: Bare("GORACE"), Priority: PriorityLow})
		return wrote(fmt.Fprintf(os.Stdout, "ids %t\nrun %t %d\nfore %t %d\n", idsSet(), errors.Is(errR, errLowSetID), run.Code, errors.Is(errF, errLowSetID), fore.Code)), true
	case "disclaim-refused":
		exe, err := os.Executable()
		if err != nil {
			return wrote(0, err), true
		}
		res, err := Run(context.Background(), Cmd{Path: exe, Args: []string{helperMode + "priority-child"}, Env: Bare("GORACE"), Timeout: longEnough, MaxOutput: 1 << 20, Disclaim: true})
		return wrote(fmt.Fprintf(os.Stdout, "ids %t\nrefused %t not held %t unsupported %t code %d\n", idsSet(), errors.Is(err, ErrRefused), errors.Is(err, ErrNotHeld), errors.Is(err, errors.ErrUnsupported), res.Code)), true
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

// priorityTree is the priority-tree helper of p and own. It holds its thread, whose nice alone
// setOwnPriority sets on Linux, and which the start then forks from.
func priorityTree(p, own string) int {
	n, errN := strconv.Atoi(p)
	o, errO := strconv.Atoi(own)
	if err := errors.Join(errN, errO); err != nil {
		return wrote(0, err)
	}
	runtime.LockOSThread()
	if err := setOwnPriority(o); err != nil {
		return wrote(0, err)
	}
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	tree, err := Start(Detached{Path: exe, Args: []string{helperMode + "priority"}, Env: Bare("GORACE"), Output: os.Stdout, Priority: Priority(n)})
	if errors.Is(err, ErrRefused) && errors.Is(err, ErrNotHeld) && tree.Leader == nil {
		return wrote(os.Stdout.WriteString("refused\n"))
	}
	if err != nil {
		return wrote(0, err)
	}
	_, err = tree.Leader.Wait()
	return wrote(0, err)
}

// priorityLine writes who, this process's priority and a newline to stdout.
func priorityLine(who string) int {
	p, err := ownPriority()
	if err != nil {
		return wrote(0, err)
	}
	return wrote(fmt.Fprintf(os.Stdout, "%s %d\n", who, p))
}
