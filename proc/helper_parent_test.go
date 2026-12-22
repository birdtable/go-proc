package proc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"
)

// parentModes runs the helper modes of EndWithParent's rows, and says whether mode and args are one:
//
//   - end-with-parent <binary> [<reaper>...]: a caller the test kills: runs, by Run with
//     EndWithParent and no Grace, the helper parent-leader <binary>, its output given to this
//     helper's stdout, with reaper, when given, as the reaper's program and arguments
//     (seams.reaper); writes "returned" once Run returns, which a killed caller never does;
//   - parent-leader <binary>: writes "leader <pid>", starts the helper hold-while <binary> with its
//     own stdout, writes "grandchild <pid>", then holds while process binary lives. Neither ends
//     with its caller by itself: both hold while the test binary lives, and end within moments of
//     its end;
//   - detach-parent <how> <binary>: a starter the test kills: starts the helper tree hold <binary> by
//     Start, with this helper's stdout as its output, writes "leader " and its pid, does what how
//     says (detachParent), writes "did " and how, each line ended by a newline, then holds while
//     process binary lives.
func parentModes(mode string, args []string) (int, bool) {
	switch {
	case mode == "end-with-parent" && len(args) >= 1:
		exe, err := os.Executable()
		if err != nil {
			return wrote(0, err), true
		}
		c := Cmd{Path: exe, Args: []string{helperMode + "parent-leader", args[0]}, Env: Bare("GORACE"), Timeout: longEnough, MaxOutput: 1 << 20, Drain: drainWait, Stdout: os.Stdout, Stderr: os.Stderr, EndWithParent: true}
		if len(args) > 1 {
			c.seam = &seams{reaper: args[1:]}
		}
		res, err := Run(context.Background(), c)
		return wrote(fmt.Fprintf(os.Stdout, "returned %v Code %d\n", err, res.Code)), true
	case mode == "parent-leader" && len(args) == 1:
		if code := wrote(fmt.Fprintf(os.Stdout, "leader %d\n", os.Getpid())); code != 0 {
			return code, true
		}
		child, err := helping("hold-while", args[0])
		if err != nil {
			return wrote(0, err), true
		}
		if code := wrote(fmt.Fprintf(os.Stdout, "grandchild %d\n", child.Process.Pid)); code != 0 {
			return code, true
		}
		return holdWhile(args[0]), true
	case mode == "detach-parent" && len(args) == 2:
		return detachParent(args[0], args[1]), true
	}
	return 0, false
}

// detachParent is the detach-parent helper. how is held, with EndWithParent, or loose, without it;
// leaves and leaves-loose, those two with Breakaway; or one with EndWithParent and then a step:
// released, whose Leader is released, dropped, whose Leader is collected once a line is read from
// stdin, and reaped, whose leader exits 0 once it has started its own child, and is reaped by
// Leader.Wait.
func detachParent(how, binary string) int {
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	leader := "hold"
	if how == "reaped" {
		leader = "exit"
	}
	tree, err := Start(Detached{
		Path: exe, Args: []string{helperMode + "tree", leader, binary}, Output: os.Stdout,
		EndWithParent: how != "loose" && how != "leaves-loose",
		Breakaway:     how == "leaves" || how == "leaves-loose",
	})
	if err != nil {
		return wrote(0, err)
	}
	if code := wrote(fmt.Fprintf(os.Stdout, "leader %d\n", tree.Leader.Pid())); code != 0 {
		return code
	}
	switch how {
	case "held", "loose", "leaves", "leaves-loose":
	case "released":
		err = tree.Leader.Release()
	case "dropped":
		if _, err = bufio.NewReader(os.Stdin).ReadString('\n'); err == nil {
			err = collected(&tree)
		}
	case "reaped":
		_, err = tree.Leader.Wait()
	default:
		err = fmt.Errorf("no way %q to hold a tree", how)
	}
	if err != nil {
		return wrote(0, err)
	}
	if code := wrote(fmt.Fprintf(os.Stdout, "did %s\n", how)); code != 0 {
		return code
	}
	code := holdWhile(binary)
	runtime.KeepAlive(tree.Leader)
	return code
}

// collected drops tree's Leader and returns once the collector has taken it, and has run again
// since, so what only the Leader kept is taken too.
func collected(tree *Tree) error {
	taken := make(chan struct{})
	runtime.AddCleanup(tree.Leader, func(c chan struct{}) { close(c) }, taken)
	tree.Leader = nil
	upper := time.NewTimer(endSettle)
	defer upper.Stop()
	for {
		runtime.GC()
		select {
		case <-taken:
			runtime.GC()
			runtime.GC()
			return nil
		case <-upper.C:
			return errors.New("the dropped Leader was not collected")
		case <-time.After(10 * time.Millisecond):
		}
	}
}
