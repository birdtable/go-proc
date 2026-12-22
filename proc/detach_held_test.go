//go:build linux || darwin || windows

package proc

import (
	"bufio"
	"io"
	"os"
	"strconv"
	"testing"
	"time"
)

// startedTree is a tree a starter, the detach-parent helper, started and holds the Leader of, or let go.
type startedTree struct {
	starter    *process
	leader     treePid // zero where the leader is reaped
	grandchild treePid
}

// startsTree has the detach-parent helper of how, started by start, start a tree whose leader and
// grandchild hold while this test binary lives, so neither ends with the starter by itself. It gives
// them once the starter has done what how says. A starter of dropped is told to only once the tree's
// lines are read and its processes found, so a tree the collector ends is the row's to name, and no
// line is waited for that an ended tree never writes. What still runs as the test ends is ended.
func startsTree(t *testing.T, how string, start func(*process) error) startedTree {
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
	starter := &process{Path: exe, Args: []string{exe, helperMode + "detach-parent", how, strconv.Itoa(os.Getpid())}, Stdout: w, Stderr: w}
	in, err := starter.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	err = start(starter)
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reap(starter) })
	out, told := bufio.NewReader(r), how == "dropped"
	n := 4
	if told {
		n = 3 // all but what it did
	}
	got := lines(t, out, n)
	s := startedTree{starter: starter, grandchild: treePidOf(t, "grandchild", got["grandchild"])}
	if how != "reaped" {
		s.leader = treePidOf(t, "leader", got["leader"])
	}
	if told {
		if _, err := io.WriteString(in, "\n"); err != nil {
			t.Fatalf("telling the starter to go on: %v", err)
		}
		got = lines(t, out, 1)
	}
	if got["did"] != how {
		t.Fatalf("the starter wrote that it did %q, want %q", got["did"], how)
	}
	return s
}

// treePidOf is the running process whose pid a helper wrote, ended as the test ends if it still runs.
func treePidOf(t *testing.T, what, wrote string) treePid {
	t.Helper()
	pid, err := strconv.Atoi(wrote)
	if err != nil {
		t.Fatalf("the %s's pid %q: %v", what, wrote, err)
	}
	born, err := StartOf(pid)
	if err != nil {
		t.Fatalf("the %s, pid %d: %v, want it running", what, pid, err)
	}
	t.Cleanup(func() {
		if now, err := StartOf(pid); err == nil && now.Equal(born) {
			if p, err := os.FindProcess(pid); err == nil {
				_ = endTestProcess(&process{Process: p})
			}
		}
	})
	return treePid{what, pid, born}
}

// kill kills the starter, by SIGKILL on Unix and TerminateProcess on Windows, and reaps it.
func (s startedTree) kill(t *testing.T) {
	t.Helper()
	if err := endTestProcess(s.starter); err != nil {
		t.Fatalf("killing the starter: %v", err)
	}
	_ = s.starter.Wait() // its end is the kill's
}

// stillRun fails the row unless every p still runs once each has had endSettle to end.
func stillRun(t *testing.T, when string, ps ...treePid) {
	t.Helper()
	settled := time.After(endSettle)
	ends := make([]<-chan error, len(ps))
	for i, p := range ps {
		end, err := processEnd(p.pid)
		if err != nil {
			t.Errorf("%s, watching the %s, pid %d: %v, want it running", when, p.what, p.pid, err)
			return
		}
		ends[i] = end
	}
	<-settled
	for i, p := range ps {
		select {
		case err := <-ends[i]:
			t.Errorf("%s, the %s, pid %d, ended (%v), want it running", when, p.what, p.pid, err)
			continue
		default:
		}
		if born, err := StartOf(p.pid); err != nil || !born.Equal(p.born) {
			t.Errorf("%s, the %s, pid %d, is gone (%v), want it running", when, p.what, p.pid, err)
		}
	}
}

// TestADetachedTreeWithEndWithParentEndsWhenItsStarterIsKilled: a starter, a helper, starts a tree
// with EndWithParent, whose leader and grandchild hold while the test binary lives. The test kills
// the starter, by SIGKILL on Unix and TerminateProcess on Windows, and both are gone within
// goneWithin. Without the field both still run endSettle after the starter is killed the same way.
//
// What it costs when this fails: a program that starts a server for its own use, detached so no
// terminal ends it, is killed and leaves the server holding its port and memory with nobody to end
// it; or, without the field, a job promised to run on ends with the program that started it.
func TestADetachedTreeWithEndWithParentEndsWhenItsStarterIsKilled(t *testing.T) {
	t.Parallel()
	t.Run("with it", func(t *testing.T) {
		t.Parallel()
		s := startsTree(t, "held", startTestProcess)
		s.kill(t)
		goneBy(t, s.leader)
		goneBy(t, s.grandchild)
	})
	t.Run("without it", func(t *testing.T) {
		t.Parallel()
		s := startsTree(t, "loose", startTestProcess)
		s.kill(t)
		stillRun(t, "once the starter was killed", s.leader, s.grandchild)
	})
}

// TestTheReapOfALeaderWithEndWithParentEndsNothing: the leader of a tree with EndWithParent exits 0
// while the grandchild it started holds, and the starter reaps it by Leader.Wait, which gives no
// error. The grandchild runs on, while the starter lives and once the starter is killed.
//
// What it costs when this fails: a caller that waits for the leader, as every caller should, ends by
// that wait what the leader left running on purpose, on one system and not on another; or what was
// let go still ends with the caller.
func TestTheReapOfALeaderWithEndWithParentEndsNothing(t *testing.T) {
	t.Parallel()
	s := startsTree(t, "reaped", startTestProcess)
	stillRun(t, "once the leader was reaped", s.grandchild)
	s.kill(t)
	stillRun(t, "once the leader was reaped and then the starter killed", s.grandchild)
}

// TestALeaderLetGoOfLeavesATreeWithEndWithParentHeld: a starter of a tree with EndWithParent
// releases its Leader, or drops it and has the collector take it. The tree runs on while the starter
// lives, and ends within goneWithin once the starter is killed.
//
// What it costs when this fails: a caller that keeps only the tree's id has its tree ended at some
// later collection, at no moment it can name; or the tree outlives the caller it was to end with.
func TestALeaderLetGoOfLeavesATreeWithEndWithParentHeld(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"released", "dropped"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			s := startsTree(t, how, startTestProcess)
			stillRun(t, "with the Leader "+how, s.leader, s.grandchild)
			s.kill(t)
			goneBy(t, s.leader)
			goneBy(t, s.grandchild)
		})
	}
}

// TestStopEndsATreeWithEndWithParentAsWithoutIt: Stop, by its id, of a tree with EndWithParent ends
// its leader and grandchild, and Leader.Wait then gives the leader's state and no error.
//
// What it costs when this fails: a caller that ends its own tree in the ordinary way leaves some of
// it running, or is told by Wait that the tree was not held when it was.
func TestStopEndsATreeWithEndWithParentAsWithoutIt(t *testing.T) {
	t.Parallel()
	tree, r := detachedHelper(t, Detached{EndWithParent: true}, "tree", "hold", strconv.Itoa(os.Getpid()))
	t.Cleanup(func() { _ = Stop(tree.ID) }) // stale once stopped below
	_ = lines(t, r, 2)
	if err := Stop(tree.ID); err != nil {
		t.Fatalf("Stop(%q) of a tree with EndWithParent: %v", tree.ID, err)
	}
	drained(t, "the tree's leader and grandchild, once stopped", r)
	if state, err := tree.Leader.Wait(); err != nil || state.Success() {
		t.Errorf("the stopped leader's wait: %v, %v, want no error and an end by Stop", state, err)
	}
}
