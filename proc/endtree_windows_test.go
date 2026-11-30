package proc

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a process is read and ended by its handle, which the calls of x/sys alone open
)

// ownGroup starts c in a process group of its own.
func ownGroup(c *process) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

// runsNow is whether process pid runs with the creation time born at once.
func runsNow(_ *testing.T, pid int, born uint64) bool {
	b, live, err := createdAt(pid)
	return err == nil && b == born && live
}

// TestEndingEndsNoPidWhoseCreationTimeChanged: a process the tree's read lists with a creation time it
// does not have, as a process that took a pid since would, is not ended, while the rest of the tree is.
func TestEndingEndsNoPidWhoseCreationTimeChanged(t *testing.T) {
	t.Parallel()
	parent, child, _ := parentOf(t, "hold-while")
	root, _, err := createdAt(parent.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	theirs, _, err := createdAt(child)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = endTree(child, 0) })
	s := windowsSteps(0)
	stale := map[int]tabEntry{parent.Process.Pid: {born: root}, child: {ppid: parent.Process.Pid, born: theirs + 1}}
	s.table = func() (map[int]tabEntry, error) { return stale, nil }
	end, err := endAll(s, func(tab map[int]tabEntry) map[int]uint64 { return treeOf(tab, parent.Process.Pid, root, false, true) },
		endPlan{what: "the tree", self: os.Getpid(), settle: time.Second})
	if err != nil {
		t.Fatalf("endAll = %v", err)
	}
	if _, sent := signalledHas(end, child); sent || !runsNow(t, child, theirs) {
		t.Errorf("the child read with another creation time was ended (%v), or does not run on", end.Signalled)
	}
}

// TestEndTreeIDFromAnotherProcessEndsItsJobWithTheLeaderAndItsChild: EndTreeID, called from a second process
// on the id Start gave, ends the tree's job, with the leader and the child it started in it.
func TestEndTreeIDFromAnotherProcessEndsItsJobWithTheLeaderAndItsChild(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	tree, err := Start(Detached{Path: exe, Args: []string{helperMode + "parent-of", "hold-while", strconv.Itoa(os.Getpid())}, Output: w})
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop(tree.ID); _, _ = tree.Leader.Wait() })
	child := childOf(t, bufio.NewScanner(r))
	theirs, _, err := createdAt(child)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ender := &process{Path: exe, Args: []string{exe, helperMode + "end-id", string(tree.ID)}, Stdout: &out}
	if err := startTestProcess(ender); err != nil {
		t.Fatal(err)
	}
	if err := ender.Wait(); err != nil || !strings.HasSuffix(strings.TrimSpace(out.String()), "alive 0 err <nil>") {
		t.Fatalf("end-id said %q, %v", out.String(), err)
	}
	if stillRuns(t, child, theirs) {
		t.Errorf("the child %d runs on", child)
	}
}

// TestEndTreeIDOfAJobNoneHasIsStale: an id of the form Start gives whose job no process holds is
// ErrStale, and ends nothing.
func TestEndTreeIDOfAJobNoneHasIsStale(t *testing.T) {
	t.Parallel()
	if _, err := EndTreeID(TreeID(jobPrefix+strings.Repeat("0", 32)), time.Second); !errors.Is(err, ErrStale) {
		t.Fatalf("EndTreeID of a job no process holds = %v, want ErrStale", err)
	}
}

// TestEndOpenedCountsNoTerminateThatWasRefused: endOpened, of this process's own handle and creation
// time, with a stand-in terminate, counts an answer of nil as ended, ERROR_ACCESS_DENIED, which
// Windows answers for a process already exiting, as nothing ended and no error, and any other error
// as nothing ended, with it; a creation time that differs calls no terminate. No process is ended.
func TestEndOpenedCountsNoTerminateThatWasRefused(t *testing.T) {
	t.Parallel()
	h := windows.CurrentProcess()
	born, err := creation(h)
	if err != nil {
		t.Fatal(err)
	}
	other := errors.New("another refusal")
	for _, c := range []struct {
		name   string
		born   uint64
		answer error
		ended  bool
		want   error
		calls  int
	}{
		{"a terminate that answers nil", born, nil, true, nil, 1},
		{"a terminate refused with ERROR_ACCESS_DENIED", born, windows.ERROR_ACCESS_DENIED, false, nil, 1},
		{"a terminate refused otherwise", born, other, false, other, 1},
		{"a creation time that differs", born + 1, nil, false, nil, 0},
	} {
		calls := 0
		ended, err := endOpened(h, c.born, func(windows.Handle, uint32) error { calls++; return c.answer })
		if ended != c.ended || !errors.Is(err, c.want) || (c.want == nil && err != nil) || calls != c.calls {
			t.Errorf("%s: endOpened = %v, %v after %d calls, want %v, %v after %d", c.name, ended, err, calls, c.ended, c.want, c.calls)
		}
	}
}

// TestProcessTableHoldsThisProcessAndNoExitedChildAsAlive: the ending's read of the system's
// processes, by the one Toolhelp walk Table and parentsOf read too, holds this process with its
// parent and creation time, no group and not dead; and a child that has exited, a handle to it still
// open so Windows keeps it, either dead or not at all.
//
// What it costs when this fails: the ending reads no tree from a walk that lists nothing, or waits
// out its settle on a process that has exited as though it ran on.
func TestProcessTableHoldsThisProcessAndNoExitedChildAsAlive(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(exe, "-test.run=^$")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Wait() //nolint:errcheck // reaped once read
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(child.Process.Pid)) //nolint:gosec // G115: a pid Windows gave
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h) //nolint:errcheck // a handle only waited on
	if ev, err := windows.WaitForSingleObject(h, windows.INFINITE); err != nil || ev != windows.WAIT_OBJECT_0 {
		t.Fatalf("waiting for the child to exit: %d, %v", ev, err)
	}
	tab, err := processTable(procRoot{})
	born, _, errB := createdAt(os.Getpid())
	if want := (tabEntry{ppid: os.Getppid(), born: born}); err != nil || errB != nil || tab[os.Getpid()] != want {
		t.Errorf("processTable holds this process (%d) as %+v, %v (%v); want %+v", os.Getpid(), tab[os.Getpid()], err, errB, want)
	}
	if e, ok := tab[child.Process.Pid]; ok && !e.dead {
		t.Errorf("processTable holds the exited child (%d) as %+v; want it dead or left out", child.Process.Pid, e)
	}
}
