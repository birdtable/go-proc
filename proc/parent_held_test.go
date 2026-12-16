//go:build linux || darwin || windows

package proc

import (
	"bufio"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestARunWithEndWithParentEndsItsWholeTreeWhenItsCallerIsKilled: a caller, a helper, runs a leader
// with EndWithParent; the leader starts a grandchild, and both hold while the test binary lives, so
// neither ends by itself. The test kills the caller, by SIGKILL on Unix and TerminateProcess on
// Windows, which no deferred call or handler of it sees, and both the leader and the grandchild are
// gone within goneWithin, each watched by its pid and its start. On Linux and macOS the reaper kills
// the group; on Windows the run's job, set to kill on close, ends with its one handle.
//
// What it costs when this fails: a caller killed by SIGKILL, by an OOM killer, a supervisor's
// timeout or a user, leaves its run's tree running with nobody to end it: builds, servers and
// shells that hold ports, files and memory until the machine restarts.
func TestARunWithEndWithParentEndsItsWholeTreeWhenItsCallerIsKilled(t *testing.T) {
	t.Parallel()
	for _, p := range killedCaller(t) {
		goneBy(t, p)
	}
}

// goneWithin is how long goneBy waits for a process of the tree to end once its caller is killed:
// far longer than a kill and a reap take, short of go test's timeout.
const goneWithin = 30 * time.Second

// A treePid is a process of the tree a killed caller left, by its pid and its start.
type treePid struct {
	what string
	pid  int
	born Born
}

// killedCaller starts the end-with-parent helper, with reaper as the reaper's argv when given, reads
// the pids of the tree its run started, the leader and its grandchild, and their starts, then kills
// the helper, by SIGKILL on Unix and TerminateProcess on Windows, and reaps it. It gives the two.
func killedCaller(t *testing.T, reaper ...string) []treePid {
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
	args := append([]string{exe, helperMode + "end-with-parent", strconv.Itoa(os.Getpid())}, reaper...)
	caller := &process{Path: exe, Args: args, Stdout: w}
	err = startTestProcess(caller)
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reap(caller) })
	scan := bufio.NewScanner(r)
	var tree []treePid
	for _, what := range []string{"leader", "grandchild"} {
		if !scan.Scan() {
			t.Fatalf("the caller's run wrote no %s line: %v", what, scan.Err())
		}
		pid, err := strconv.Atoi(strings.TrimPrefix(scan.Text(), what+" "))
		if err != nil || !strings.HasPrefix(scan.Text(), what+" ") {
			t.Fatalf("the caller's run wrote %q, want %s and a pid", scan.Text(), what)
		}
		born, err := StartOf(pid)
		if err != nil {
			t.Fatalf("the %s, pid %d, while its caller lives: %v", what, pid, err)
		}
		tree = append(tree, treePid{what, pid, born})
	}
	if err := endTestProcess(caller); err != nil {
		t.Fatalf("killing the caller: %v", err)
	}
	_ = caller.Wait()
	return tree
}

// goneBy fails the row unless p ends within goneWithin, as processEnd sees it: by a pidfd on Linux,
// a kqueue on macOS and a handle on Windows. Once the watch is set, a pid no process has, or one
// with another start, which took it after p was reaped, is p gone already, and the watch, which
// may name that other process, is not waited for.
func goneBy(t *testing.T, p treePid) {
	t.Helper()
	end, err := processEnd(p.pid)
	if err != nil {
		t.Errorf("watching the %s, pid %d: %v", p.what, p.pid, err)
		return
	}
	if born, err := StartOf(p.pid); errors.Is(err, ErrNoProcess) || err == nil && born != p.born {
		return
	}
	upper := time.NewTimer(goneWithin)
	defer upper.Stop()
	select {
	case err := <-end:
		if err != nil {
			t.Errorf("watching the %s, pid %d: %v", p.what, p.pid, err)
		}
	case <-upper.C:
		t.Errorf("the %s, pid %d, still runs %v after its caller was killed, want it ended with the caller", p.what, p.pid, goneWithin)
	}
}
