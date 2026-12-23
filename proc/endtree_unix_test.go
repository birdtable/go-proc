//go:build linux || darwin

package proc

import (
	"bufio"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ownGroup starts c in a session, and so a process group, of its own.
func ownGroup(c *process) { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// TestEndTreeKillsAChildThatIgnoresTerm: a child that ignores SIGTERM is sent it, then SIGKILL once the
// grace has passed, and is in Signalled and not in Alive.
func TestEndTreeKillsAChildThatIgnoresTerm(t *testing.T) {
	t.Parallel()
	parent, child, lines := parentOf(t, "term-ignore")
	if line, ok := lines.next(); !ok || line != "ready" {
		t.Fatalf("the child did not say ready: %q, %v", line, lines.scan.Err())
	}
	start := time.Now()
	end, err := EndTree(parent.Process.Pid, time.Second)
	if err != nil {
		t.Fatalf("EndTree = %v, %+v", err, end)
	}
	if took := time.Since(start); took < time.Second {
		t.Errorf("EndTree took %v, less than the grace the child had to outlast", took)
	}
	born, ok := signalledHas(end, child)
	if !ok || len(end.Alive) != 0 || stillRuns(t, child, born) {
		t.Errorf("Signalled %v, Alive %v: want the child %d signalled and none alive", end.Signalled, end.Alive, child)
	}
}

// TestEndingSignalsNoPidWhoseStartTimeChanged: a process the tree's read lists with a start time it
// does not have, as a process that took a pid since would, is sent nothing and runs on, while the
// rest of the tree is ended.
func TestEndingSignalsNoPidWhoseStartTimeChanged(t *testing.T) {
	t.Parallel()
	parent, child, _ := parentOf(t, "hold-while")
	r, err := procOwn(procFS{dir: procMount})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.close() }()
	root, err := processEntry(r, parent.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := processEntry(r, child)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = signalPid(syscall.Kill, child, syscall.SIGKILL) })
	s := unixSteps(r, parent.Process.Pid, root.born, false)
	stale := map[int]tabEntry{parent.Process.Pid: root, child: {ppid: parent.Process.Pid, born: theirs.born + 1}}
	s.table = func() (map[int]tabEntry, error) { return stale, nil }
	end, err := endAll(s, func(tab map[int]tabEntry) map[int]uint64 {
		return treeOf(tab, parent.Process.Pid, root.born, false, false)
	},
		endPlan{what: "the tree", term: true, self: os.Getpid(), grace: time.Second, settle: time.Second})
	if err != nil {
		t.Fatalf("endAll = %v", err)
	}
	if _, sent := signalledHas(end, child); sent || !runsNow(t, child, theirs.born) {
		t.Errorf("the child read with another start time was signalled (%v), or does not run on", end.Signalled)
	}
	if _, sent := signalledHas(end, parent.Process.Pid); !sent {
		t.Errorf("the parent was not signalled: %v", end.Signalled)
	}
}

// TestEndingCountsAChildWhoseReadFailsAsAlive: a live child whose read fails with EMFILE, as with no
// file descriptor left, is in Alive, is sent nothing and runs on, and the ending's error is the
// read's. The control, the same child ended with its read passing, is signalled and has ended, with
// no error.
//
// What it costs when this fails: a caller out of file descriptors is told that a process it never
// signalled has ended.
func TestEndingCountsAChildWhoseReadFailsAsAlive(t *testing.T) {
	t.Parallel()
	parent, child, _ := parentOf(t, "hold-while")
	r, err := procOwn(procFS{dir: procMount})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.close() })
	root, err := processEntry(r, parent.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := processEntry(r, child)
	if err != nil {
		t.Fatal(err)
	}
	end := func(pid int, born uint64, read entryRead) (TreeEnd, error) {
		return endAll(unixStepsBy(r, pid, born, false, syscall.Kill, read), func(tab map[int]tabEntry) map[int]uint64 {
			return treeOf(tab, pid, born, false, false)
		}, endPlan{what: "the tree", term: true, self: os.Getpid(), grace: time.Second, settle: time.Second})
	}
	got, err := end(parent.Process.Pid, root.born, func(r procRoot, pid int) (tabEntry, error) {
		if pid == child {
			return tabEntry{}, syscall.EMFILE
		}
		return processEntry(r, pid)
	})
	if _, sent := signalledHas(got, child); sent || !slices.Contains(got.Alive, TreeProcess{child, theirs.born}) || !errors.Is(err, syscall.EMFILE) {
		t.Errorf("the ending of a tree whose child %d cannot be read = %+v, %v; want it in Alive, not signalled, and EMFILE", child, got, err)
	}
	if !runsNow(t, child, theirs.born) {
		t.Errorf("the child %d that could not be read does not run on", child)
	}
	got, err = end(child, theirs.born, nil)
	if _, sent := signalledHas(got, child); !sent || len(got.Alive) != 0 || err != nil || stillRuns(t, child, theirs.born) {
		t.Errorf("the ending of the same child with its read passing = %+v, %v; want it signalled and ended", got, err)
	}
}

// startTree starts a detached tree whose leader starts a child in a session of its own, and returns
// it with that child's pid.
func startTree(t *testing.T) (Tree, int) {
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
	tree, err := Start(Detached{Path: exe, Args: []string{helperMode + "parent-of", "hold-while", strconv.Itoa(os.Getpid())}, Output: w})
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop(tree.ID); _, _ = tree.Leader.Wait() })
	return tree, childOf(t, bufio.NewScanner(r))
}

// TestEndTreeIDFromAnotherProcessEndsAChildInANewSession: EndTreeID, called from a second process on
// the id Start gave, ends the leader and a child it started in a session of its own.
func TestEndTreeIDFromAnotherProcessEndsAChildInANewSession(t *testing.T) {
	t.Parallel()
	tree, child := startTree(t)
	r, err := procOwn(procFS{dir: procMount})
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := processEntry(r, child)
	_ = r.close()
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, err := (&process{Path: exe, Args: []string{exe, helperMode + "end-id", string(tree.ID)}}).Output()
	if err != nil || !strings.HasSuffix(strings.TrimSpace(string(out)), "alive 0 err <nil>") {
		t.Fatalf("end-id said %q, %v", out, err)
	}
	if stillRuns(t, child, theirs.born) {
		t.Errorf("the child %d runs on", child)
	}
	if _, err := tree.Leader.Wait(); err != nil {
		t.Errorf("the leader's wait: %v", err)
	}
}

// TestEndTreeIDOfAnIDWithAnotherStartTimeIsStale: an id whose start time is one more than its live
// leader's is ErrStale, and the leader runs on.
func TestEndTreeIDOfAnIDWithAnotherStartTimeIsStale(t *testing.T) {
	t.Parallel()
	tree, _ := startTree(t)
	parts := strings.Split(string(tree.ID), ".")
	born, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	parts[1] = strconv.FormatUint(born+1, 10)
	if _, err := EndTreeID(TreeID(strings.Join(parts, ".")), time.Second); !errors.Is(err, ErrStale) {
		t.Fatalf("EndTreeID of the id one tick later = %v, want ErrStale", err)
	}
	if !runsNow(t, tree.Leader.Pid(), born) {
		t.Error("the leader does not run on")
	}
}

// runsNow is whether process pid runs with the start time born at once.
func runsNow(t *testing.T, pid int, born uint64) bool {
	t.Helper()
	r, err := procOwn(procFS{dir: procMount})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.close() }()
	e, err := processEntry(r, pid)
	return err == nil && e.born == born && !e.dead
}
