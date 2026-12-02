package proc

import (
	"bufio"
	"fmt"
	"os"
	"runtime"
	"strconv"
)

// memoryModes runs the helper modes of the Sampling rows, and says whether mode and args are one:
//
//   - hog-hold <mib>: allocates and writes mib MiB, as hog does, writes "done" and a newline, and
//     holds what it allocated while it holds.
//   - hog-kids <mib>: starts hog-hold <mib> with this helper's stdout and stderr, reads a line from
//     its stdin, then starts a second hog-hold <mib> and holds; so the second starts mid-run, when
//     the test says.
//   - hog-tree <mib>: starts hog-hold <mib>, its stdout a pipe of this helper's own, and once that
//     child has said "done", allocates and writes mib MiB itself, writes "ready" and a newline, and
//     holds until a line or the end of its stdin, when it kills the child, waits for it and exits 0;
//     so Attach's rows sample a program and its child, and end it when the test says.
func memoryModes(mode string, args []string) (int, bool) {
	if len(args) != 1 {
		return 0, false
	}
	switch mode {
	case "hog-hold":
		mib, err := strconv.Atoi(args[0])
		if err != nil {
			return 2, true
		}
		held := hog(mib)
		code := wrote(os.Stdout.WriteString("done\n"))
		if code == 0 {
			code = then("hold")
		}
		runtime.KeepAlive(held)
		return code, true
	case "hog-kids":
		if _, err := helping("hog-hold", args[0]); err != nil {
			return wrote(0, err), true
		}
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			return wrote(0, fmt.Errorf("no line on stdin to start the second child by: %w", err)), true
		}
		if _, err := helping("hog-hold", args[0]); err != nil {
			return wrote(0, err), true
		}
		return then("hold"), true
	case "hog-tree":
		return hogTree(args[0]), true
	}
	return 0, false
}

// hogTree is the hog-tree helper.
func hogTree(arg string) int {
	mib, err := strconv.Atoi(arg)
	if err != nil {
		return 2
	}
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	said, says, err := os.Pipe()
	if err != nil {
		return wrote(0, err)
	}
	child := &process{Path: exe, Args: []string{exe, helperMode + "hog-hold", arg}, Stdout: says, Stderr: os.Stderr}
	err = startTestProcess(child)
	_ = says.Close()
	if err != nil {
		return wrote(0, err)
	}
	defer func() { _, _ = endTestProcess(child), child.Wait() }()
	if line, err := bufio.NewReader(said).ReadString('\n'); line != "done\n" {
		return wrote(0, fmt.Errorf("the child said %q, %v, want done", line, err))
	}
	held := hog(mib)
	if code := wrote(os.Stdout.WriteString("ready\n")); code != 0 {
		return code
	}
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n') // a line, or the end of stdin: either ends the tree
	runtime.KeepAlive(held)
	return 0
}
