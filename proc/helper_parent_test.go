package proc

import (
	"context"
	"fmt"
	"os"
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
//     its end.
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
	}
	return 0, false
}
