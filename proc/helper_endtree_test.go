//go:build linux || darwin || windows

package proc

import (
	"bufio"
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
	}
	return 0, false
}

// parentOf starts the parent-of helper of mode, and returns it, the pid of the child it started, and
// its output's lines after that one.
func parentOf(t *testing.T, mode string) (*process, int, *bufio.Scanner) {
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
	t.Cleanup(func() { _ = parent.Wait() })
	lines := bufio.NewScanner(r)
	child := childOf(t, lines)
	return parent, child, lines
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
