//go:build linux || darwin || windows

package proc

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// endTreeModes runs the helper modes of EndTree's rows, and says whether mode and args are one:
//
//   - parent-of <mode> <binary>: starts the helper <mode> <binary> in a process group of its own
//     (on Unix a session of its own), writes "child <pid>", then holds while process binary lives;
//   - term-ignore <binary>: ignores SIGTERM, writes "ready", then holds while process binary lives;
//   - end-id <id>: calls EndTreeID on id with a grace of one second and writes what it answered.
//   - run-nested <file> <how> <binary>: runs, by Run with no Grace, the helper spawn-pid <file> <how>
//     <binary>, and waits for it: a run nested in the tree of the run that runs this one;
//   - run-nested-ignoring <file> <how> <binary>: run-nested, with SIGTERM ignored;
//   - spawn-pid <file> <how> <binary>: starts the helper pid-file <file> <how> <binary>, in a session of
//     its own where how is "setsid", then holds while process binary lives;
//   - group-of <binary> <mode> <args...>: ignores SIGTERM, starts the helper <mode> <args...> in its own
//     process group, and holds while process binary lives;
//   - term-spawn <file> <binary>: at its first SIGTERM, starts the helper pid-file <file> - <binary> in a
//     session of its own, then holds while process binary lives;
//   - term-count <file> <binary>: writes a line to <file> at each SIGTERM, holding while process binary
//     lives;
//   - pid-file <file> <how> <binary>: ignores SIGTERM where how is "ignore-term", writes its pid to
//     <file>, then holds while process binary lives.
func endTreeModes(mode string, args []string) (int, bool) {
	switch {
	case mode == "parent-of" && len(args) == 2:
		exe, err := os.Executable()
		if err != nil {
			return wrote(0, err), true
		}
		child := &process{Path: exe, Args: []string{exe, helperMode + args[0], args[1]}, Stdout: os.Stdout, Stderr: os.Stderr}
		ownGroup(child)
		if err := startTestProcess(child); err != nil {
			return wrote(0, err), true
		}
		if code := wrote(fmt.Fprintf(os.Stdout, "child %d\n", child.Process.Pid)); code != 0 {
			return code, true
		}
		return holdWhile(args[1]), true
	case mode == "term-ignore" && len(args) == 1:
		signal.Ignore(syscall.SIGTERM)
		if code := wrote(fmt.Fprintln(os.Stdout, "ready")); code != 0 {
			return code, true
		}
		return holdWhile(args[0]), true
	case mode == "end-id" && len(args) == 1:
		end, err := EndTreeID(TreeID(args[0]), time.Second)
		return wrote(fmt.Fprintf(os.Stdout, "signalled %d alive %d err %v\n", len(end.Signalled), len(end.Alive), err)), true
	case mode == "group-of" && len(args) >= 2:
		return groupOf(args), true
	case mode == "term-spawn" && len(args) == 2:
		return termSpawn(args[0], args[1]), true
	case mode == "term-count" && len(args) == 2:
		return termCount(args[0], args[1]), true
	case mode == "run-nested-ignoring" && len(args) == 3:
		signal.Ignore(syscall.SIGTERM)
		return runNested(args), true
	case mode == "run-nested" && len(args) == 3:
		return runNested(args), true
	case mode == "spawn-pid" && len(args) == 3:
		return spawnPid(args), true
	case mode == "pid-file" && len(args) == 3:
		if args[1] == "ignore-term" {
			signal.Ignore(syscall.SIGTERM)
		}
		if err := os.WriteFile(args[0]+".tmp", []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			return wrote(0, err), true
		}
		if err := os.Rename(args[0]+".tmp", args[0]); err != nil {
			return wrote(0, err), true
		}
		return holdWhile(args[2]), true
	}
	return 0, false
}

// parentOf starts the parent-of helper of mode, and returns it, the pid of the child it started, and
// its output's other lines.
func parentOf(t *testing.T, mode string) (*process, int, *helperLines) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	parent := &process{Path: exe, Args: []string{exe, helperMode + "parent-of", mode, strconv.Itoa(os.Getpid())}, Stdout: w, Stderr: os.Stderr}
	err = startTestProcess(parent)
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reap(parent) })
	lines := &helperLines{scan: bufio.NewScanner(r)}
	child, err := lines.child()
	if err != nil {
		t.Fatal(err)
	}
	return parent, child, lines
}

// helperLines reads a helper's output by lines. A parent-of helper and the child it starts write to
// one pipe, so the child's first line may come before the parent's "child <pid>".
type helperLines struct {
	scan *bufio.Scanner
	held []string // lines read before the one a read looked for, in the order they came
}

// next gives the next line, the held lines first, and false at the output's end.
func (l *helperLines) next() (string, bool) {
	if len(l.held) > 0 {
		line := l.held[0]
		l.held = l.held[1:]
		return line, true
	}
	if !l.scan.Scan() {
		return "", false
	}
	return l.scan.Text(), true
}

// child reads to the line "child <pid>" and gives that pid. The lines that came before it are held,
// for next to give.
func (l *helperLines) child() (int, error) {
	var before []string
	for {
		line, ok := l.next()
		if !ok {
			return 0, fmt.Errorf("no child line after %q: %w", before, l.scan.Err())
		}
		if n, found := strings.CutPrefix(line, "child "); found {
			pid, err := strconv.Atoi(n)
			if err != nil {
				return 0, fmt.Errorf("the child line %q", line)
			}
			l.held = slices.Concat(before, l.held)
			return pid, nil
		}
		before = append(before, line)
	}
}

// TestAParentOfHelpersTwoLinesAreReadInEitherOrder: the parent's "child <pid>" and its child's
// "ready", in either order, give the pid, and then "ready".
func TestAParentOfHelpersTwoLinesAreReadInEitherOrder(t *testing.T) {
	t.Parallel()
	for _, out := range []string{"child 42\nready\n", "ready\nchild 42\n"} {
		lines := &helperLines{scan: bufio.NewScanner(strings.NewReader(out))}
		pid, err := lines.child()
		line, ok := lines.next()
		if pid != 42 || err != nil || line != "ready" || !ok {
			t.Errorf("%q: child %d, %v, then %q, %v; want 42, then ready", out, pid, err, line, ok)
		}
	}
}

// childOf reads the line "child <pid>" from lines.
func childOf(t *testing.T, lines *bufio.Scanner) int {
	t.Helper()
	if !lines.Scan() {
		t.Fatalf("no child line: %v", lines.Err())
	}
	word, n, _ := strings.Cut(lines.Text(), " ")
	pid, err := strconv.Atoi(n)
	if word != "child" || err != nil {
		t.Fatalf("the child line %q", lines.Text())
	}
	return pid
}

// signalledHas is whether end.Signalled holds pid, and its start time.
func signalledHas(end TreeEnd, pid int) (uint64, bool) {
	i := slices.IndexFunc(end.Signalled, func(p TreeProcess) bool { return p.Pid == pid })
	if i < 0 {
		return 0, false
	}
	return end.Signalled[i].Born, true
}

// TestEndTreeEndsAChildInAGroupOfItsOwn: a parent that started a child in a group (on Unix a session)
// of its own is ended with that child, which no kill of the parent's group reaches.
func TestEndTreeEndsAChildInAGroupOfItsOwn(t *testing.T) {
	t.Parallel()
	parent, child, _ := parentOf(t, "hold-while")
	end, err := EndTree(parent.Process.Pid, time.Second)
	if err != nil {
		t.Fatalf("EndTree = %v, %+v", err, end)
	}
	born, ok := signalledHas(end, child)
	if _, root := signalledHas(end, parent.Process.Pid); !ok || !root {
		t.Fatalf("Signalled = %v, want the parent %d and the child %d", end.Signalled, parent.Process.Pid, child)
	}
	if len(end.Alive) != 0 || stillRuns(t, child, born) {
		t.Errorf("Alive = %v, or the child %d runs on", end.Alive, child)
	}
}

// stillRuns is whether process pid runs with the start time born once it has had endSettle to end: a
// process killed has that long to exit.
func stillRuns(t *testing.T, pid int, born uint64) bool {
	t.Helper()
	if !runsNow(t, pid, born) {
		return false
	}
	end, err := processEnd(pid)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-end:
		return false
	case <-time.After(endSettle):
		return runsNow(t, pid, born)
	}
}

// runNested is the run-nested helper: Run of spawn-pid, which waits until that run is killed or the
// test binary ends.
func runNested(args []string) int {
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	_, err = Run(context.Background(), Cmd{
		Path: exe, Args: append([]string{helperMode + "spawn-pid"}, args...), Timeout: holdFor, MaxOutput: 1 << 10,
	})
	return wrote(0, err)
}

// spawnPid is the spawn-pid helper.
func spawnPid(args []string) int {
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	child := &process{Path: exe, Args: append([]string{exe, helperMode + "pid-file"}, args...), Stdout: os.Stdout, Stderr: os.Stderr}
	if args[1] == "setsid" {
		ownGroup(child)
	}
	if err := startTestProcess(child); err != nil {
		return wrote(0, err)
	}
	return holdWhile(args[2])
}

// groupOf is the group-of helper.
func groupOf(args []string) int {
	signal.Ignore(syscall.SIGTERM)
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	member := &process{Path: exe, Args: append([]string{exe, helperMode + args[1]}, args[2:]...), Stdout: os.Stdout}
	if err := startTestProcess(member); err != nil {
		return wrote(0, err)
	}
	return holdWhile(args[0])
}

// termSpawn is the term-spawn helper.
func termSpawn(file, binary string) int {
	terms := make(chan os.Signal, 8)
	signal.Notify(terms, syscall.SIGTERM)
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	go func() {
		<-terms
		child := &process{Path: exe, Args: []string{exe, helperMode + "pid-file", file, "-", binary}}
		ownGroup(child)
		_ = startTestProcess(child)
	}()
	return holdWhile(binary)
}

// termCount is the term-count helper.
func termCount(file, binary string) int {
	terms := make(chan os.Signal, 8)
	signal.Notify(terms, syscall.SIGTERM)
	go func() {
		for range terms {
			if f, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600); err == nil {
				_, _ = f.WriteString("term\n")
				_ = f.Close()
			}
		}
	}()
	return holdWhile(binary)
}

// reap ends c, a helper a test started, by endTestProcess, and waits for it. A helper that holds
// while the test binary lives never ends by itself, so a wait alone, in the cleanup of a row that
// failed before the helper was ended, would hold the package to go test's timeout. A helper a row
// has already waited for is not signalled again: its pid may now be another process's.
func reap(c *process) {
	if c.ProcessState == nil {
		_ = endTestProcess(c)
	}
	_ = c.Wait()
}

// TestReapEndsAHelperThatHolds: reap of a helper that holds while this binary lives returns, with
// the helper killed.
func TestReapEndsAHelperThatHolds(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := &process{Path: exe, Args: []string{exe, helperMode + "hold-while", strconv.Itoa(os.Getpid())}}
	if err := startTestProcess(c); err != nil {
		t.Fatal(err)
	}
	within(t, "the reap of a helper that holds", func() { reap(c) })
	if c.ProcessState == nil || c.ProcessState.Success() {
		t.Errorf("the helper's end %v, want it killed", c.ProcessState)
	}
}
