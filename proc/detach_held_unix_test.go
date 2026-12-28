//go:build linux || darwin

package proc

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: the rows read whether a reaper was reaped, and the leader's end by signal, which package os does not name
	"testing"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the row reads the reaper's session, which package syscall reads on no Linux
)

// reaperTree starts the helper mode with args as a tree with EndWithParent, its reaper the program and
// arguments given, and gives the tree, the leader's process and what the tree writes. given is called
// with the reaper's pid before it is handed the leader's group.
func reaperTree(t *testing.T, reaper []string, given func(reaper int), mode string, args ...string) (Tree, *process, *bufio.Reader, error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root, err := procOwn(procFS{dir: procMount})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.close() }()
	here, err := place(root)
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cmd := exec.Command(exe, append([]string{helperMode + mode}, args...)...) //nolint:gosec,noctx // the test binary itself, as a helper
	cmd.Env, cmd.Stdout, cmd.Stderr = Bare("GORACE"), w, w
	tree, err := detachWith(cmd, Detached{EndWithParent: true}, root, here, detachSeams{reaper: reaper, beforeGive: given, end: endsUnnamed()})
	_ = w.Close()
	return tree, cmd, bufio.NewReader(r), err
}

// TestATreeWithEndWithParentIsInterruptedAndStoppedAndLeavesNoReaper: a tree with EndWithParent, its
// leader and child catching SIGINT, is interrupted: both say so and run on, as without the field. Its
// reaper leads a session of its own, neither this process's nor the tree's. Stop then ends the tree,
// Leader.Wait reads its SIGKILL with no error, and the reaper is gone, reaped by that Wait.
//
// What it costs when this fails: the reaper takes the signal meant for the tree, or a hangup of the
// starter's terminal, and the tree is held by nobody; or each tree leaves a shell behind.
func TestATreeWithEndWithParentIsInterruptedAndStoppedAndLeavesNoReaper(t *testing.T) {
	t.Parallel()
	var reaper int
	tree, _, r, err := reaperTree(t, reaperArgv(), func(pid int) { reaper = pid }, "answer", "catch", "leader", strconv.Itoa(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop(tree.ID) }) // stale once stopped below
	if got := lines(t, r, 2); got["leader"] != "ready" || got["child"] != "ready" {
		t.Fatalf("the answer helpers wrote %q, want the leader and the child ready", got)
	}
	if sid, err := unix.Getsid(reaper); err != nil || sid != reaper {
		t.Errorf("the reaper, pid %d, is in session %d (%v), want one of its own", reaper, sid, err)
	}
	if err := Interrupt(tree.ID); err != nil {
		t.Fatalf("Interrupt(%q): %v", tree.ID, err)
	}
	if got := lines(t, r, 2); got["leader"] != "interrupted" || got["child"] != "interrupted" {
		t.Errorf("after Interrupt the tree wrote %q, want the leader and the child interrupted", got)
	}
	if err := Stop(tree.ID); err != nil {
		t.Fatalf("Stop(%q) after Interrupt: %v, want the tree still there and killed", tree.ID, err)
	}
	drained(t, "the tree's leader and child, once stopped", r)
	killedBy(t, tree)
	if pid, err := syscall.Wait4(reaper, nil, syscall.WNOHANG, nil); !errors.Is(err, syscall.ECHILD) {
		t.Errorf("the reaper, pid %d, after the leader's Wait: wait4 gave %d and %v, want ECHILD, as it was reaped", reaper, pid, err)
	}
}

// TestATreeWhoseReaperCannotStartIsRefusedAndStartsNothing: a tree with EndWithParent whose reaper
// cannot be started, a program that is not there, is refused with an error inside ErrRefused and no
// tree, and its program never ran: the file the helper would make is not there.
//
// What it costs when this fails: a tree asked to end with its starter starts with no reaper, and
// outlives a starter killed by SIGKILL, as if never asked.
func TestATreeWhoseReaperCannotStartIsRefusedAndStartsNothing(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "made")
	tree, cmd, _, err := reaperTree(t, []string{filepath.Join(t.TempDir(), "no-shell")}, nil, "touch", file)
	if !errors.Is(err, ErrRefused) || errors.Is(err, ErrNotStarted) || tree != (Tree{}) || cmd.Process != nil {
		t.Errorf("a tree whose reaper cannot start: %+v, %v, its leader started %t, want no tree, ErrRefused, not ErrNotStarted, and no leader", tree, err, cmd.Process != nil)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the program ran: its file is there (%v), want it never started", err)
	}
}

// TestATreeWhoseReaperEndedBeforeItHadTheGroupIsEnded: a tree with EndWithParent whose reaper, sh -c
// 'exit 0', has ended before it is handed the group (the hook waits for its exit), of a program that
// holds, is an error that names the reaper and no tree, and its leader was killed and reaped.
//
// What it costs when this fails: Start gives a tree that nothing holds, or an error beside a program
// that runs on with no id to stop it by.
func TestATreeWhoseReaperEndedBeforeItHadTheGroupIsEnded(t *testing.T) {
	t.Parallel()
	tree, cmd, _, err := reaperTree(t, []string{"/bin/sh", "-c", "exit 0"}, func(pid int) { _ = exited(pid) }, "hold-while", strconv.Itoa(os.Getpid()))
	if err == nil || !strings.Contains(err.Error(), "giving EndWithParent's reaper") || tree != (Tree{}) {
		t.Errorf("a tree whose reaper ended before it had the group: %+v, %v, want no tree and the reaper's error", tree, err)
	}
	if cmd.ProcessState == nil {
		t.Fatal("the leader was not reaped")
	}
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() || ws.Signal() != syscall.SIGKILL {
		t.Errorf("the leader ended with %v, want it killed by SIGKILL", cmd.ProcessState)
	}
}

// TestTheWaitOfATreeWhoseReaperDiedSaysSoWithTheLeadersState: a tree with EndWithParent whose reaper
// reads the group, then exits 3, of a leader that exits 7: Leader.Wait gives an error that names the
// reaper, and the leader's state, exit code 7.
//
// What it costs when this fails: a tree that went without its reaper reads as one that had it, or a
// caller told of the lost reaper loses the exit code it waited for.
func TestTheWaitOfATreeWhoseReaperDiedSaysSoWithTheLeadersState(t *testing.T) {
	t.Parallel()
	tree, _, _, err := reaperTree(t, []string{"/bin/sh", "-c", "read -r g; exit 3"}, nil, "exit-code", "7")
	if err != nil {
		t.Fatal(err)
	}
	state, err := tree.Leader.Wait()
	if err == nil || !strings.Contains(err.Error(), "EndWithParent's reaper") {
		t.Errorf("the wait of a tree whose reaper died: %v, want an error naming the reaper", err)
	}
	if state == nil || state.ExitCode() != 7 {
		t.Errorf("the wait of a tree whose reaper died gave the state %v, want the leader's exit code 7", state)
	}
}
