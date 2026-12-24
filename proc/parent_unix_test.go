//go:build unix

package proc

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: the forking group starts in a process group of its own by SysProcAttr's Setpgid, which package os does not name
	"testing"
	"time"
)

// TestARunWhoseReaperCannotStartIsRefusedAndStartsNothing: a run with EndWithParent whose reaper
// cannot be started, a program that is not there, is refused with an error inside ErrRefused, Code
// -1, and its program never ran: the file the helper would make is not there.
//
// What it costs when this fails: a run asked to end with its caller starts with no reaper, and its
// tree outlives a caller killed by SIGKILL, as if never asked.
func TestARunWhoseReaperCannotStartIsRefusedAndStartsNothing(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "made")
	c := helperCmd(t, "touch", file)
	c.EndWithParent = true
	c.seam = &seams{reaper: []string{filepath.Join(t.TempDir(), "no-shell")}}
	res, err := Run(t.Context(), c)
	if !errors.Is(err, ErrRefused) || errors.Is(err, ErrNotStarted) || res.Code != -1 {
		t.Errorf("a run whose reaper cannot start: %v, Code %d, want ErrRefused, not ErrNotStarted, as the reaper is not the caller's program, and Code -1", err, res.Code)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the program ran: its file is there (%v), want it never started", err)
	}
}

// TestARunWithEndWithParentEndsAsWithoutIt: a run with EndWithParent, its reaper /bin/sh, of a
// program that writes and exits 0, ends so: no error, Code 0, End exited and its output whole. The
// reaper, told the leader ended by itself, kills nothing, and Run waits for it.
//
// What it costs when this fails: asking a run to end with its caller ends the run itself, or leaves
// a reaper behind for each run.
func TestARunWithEndWithParentEndsAsWithoutIt(t *testing.T) {
	t.Parallel()
	c := helperCmd(t, "write", "5", "0", "exit")
	c.EndWithParent = true
	res, err := Run(t.Context(), c)
	if err != nil || res.Code != 0 || res.End != EndExited || string(res.Stdout) != "ooooo" {
		t.Errorf("a run with EndWithParent: %v, Code %d, End %q, stdout %q, want Code 0, exited and ooooo", err, res.Code, res.End, res.Stdout)
	}
}

// TestARunWhoseReaperEndedBeforeItHadTheGroupEndsAtOnce: a run with EndWithParent whose reaper,
// sh -c 'exit 0', has ended before it is handed the group (the seam waits for its exit), of a
// program that holds, its Timeout 3s, ends with an error that names the reaper, Code -1, well before
// the Timeout: the run's own kill ends the group at once.
//
// What it costs when this fails: a run that has lost its reaper before it began goes on to its
// Timeout with nobody to end it if the caller dies, and its output dropped, while Run already knows.
func TestARunWhoseReaperEndedBeforeItHadTheGroupEndsAtOnce(t *testing.T) {
	t.Parallel()
	c := helperCmd(t, "hold")
	c.Timeout = 3 * time.Second
	c.EndWithParent = true
	c.seam = &seams{reaper: []string{"/bin/sh", "-c", "exit 0"}, beforeGive: func(pid int) { _ = exited(pid) }}
	began := time.Now()
	res, err := Run(t.Context(), c)
	took := time.Since(began)
	if err == nil || !strings.Contains(err.Error(), "giving EndWithParent's reaper") || res.Code != -1 || took >= 2*time.Second {
		t.Errorf("a run whose reaper ended before it had the group: %v, Code %d, after %v, want the reaper's error, Code -1, within 2s", err, res.Code, took)
	}
}

// TestARunWhoseReaperDiedWhileItWentSaysSo: a run with EndWithParent whose reaper reads the group,
// then exits 3, of a program that writes and exits 0 by itself, returns an error that names the
// reaper, on macOS as on Linux, though the group's kill finds only the leader's exit, which macOS
// answers as a group already gone.
//
// What it costs when this fails: a run that went without a reaper for part of its life, one killed
// from outside among them, reads as one that had it, and a caller trusts a guarantee it lost.
func TestARunWhoseReaperDiedWhileItWentSaysSo(t *testing.T) {
	t.Parallel()
	c := helperCmd(t, "write", "5", "0", "exit")
	c.EndWithParent = true
	c.seam = &seams{reaper: []string{"/bin/sh", "-c", "read -r g; exit 3"}}
	res, err := Run(t.Context(), c)
	if err == nil || !strings.Contains(err.Error(), "EndWithParent's reaper") {
		t.Errorf("a run whose reaper died while it went: %v, Code %d, want an error naming the reaper", err, res.Code)
	}
}

// forkChain is a process group that forks without pause: the leader writes one byte to descriptor 3,
// then each process starts the next and exits, while process $1, the test binary, lives, so a chain
// nothing kills ends with the test binary, and not before. Every process holds descriptor 3.
const forkChain = `printf x >&3; f() { kill -0 "$1" 2>/dev/null && { f "$1" & }; }; f "$1"; exit 0`

// forkTries is how many forking groups TestTheReaperLeavesNoProcessOfAGroupThatForksAsItIsKilled
// kills: one kill missed a process of such a group in about one try of six on macOS.
const forkTries = 30

// chainGone is how long a forking group's pipe may stay open once the reaper has exited: the pipe of
// a group the reaper ended closes within a millisecond on macOS, while a process one kill missed
// held it for about 6s there.
const chainGone = 2 * time.Second

// TestTheReaperLeavesNoProcessOfAGroupThatForksAsItIsKilled: the reaper, given a group that forks
// as it is killed (forkChain) and then the pipe's end with no word, as a caller's death gives it,
// leaves no process of the group, forkTries times: the pipe every process of the group holds ends
// within chainGone of the reaper's exit.
//
// What it costs when this fails: on macOS a process forked as the reaper's one kill lands runs on
// once the caller is dead, with nobody left to end it, as Run's own kill was made to prevent.
func TestTheReaperLeavesNoProcessOfAGroupThatForksAsItIsKilled(t *testing.T) {
	t.Parallel()
	for try := range forkTries {
		if !forkingGroupEnds(t, try) {
			return
		}
	}
}

// forkingGroupEnds starts forkChain in a group of its own, hands its group to a reaper started as
// Run starts one, ends the reaper's pipe with no word, waits for the reaper, and says whether the
// chain's pipe ended within chainGone, failing the row when it did not.
func forkingGroupEnds(t *testing.T, try int) bool {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	chain := &process{Path: "/bin/sh", Args: []string{"sh", "-c", forkChain, "sh", strconv.Itoa(os.Getpid())}, ExtraFiles: []*os.File{w}, SysProcAttr: &syscall.SysProcAttr{Setpgid: true}}
	err = chain.Start()
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	pgid := chain.Process.Pid
	// The leader is reaped as it exits, as a dead caller's is, so the reaper is told once none is left.
	reaped := make(chan struct{})
	go func() {
		defer close(reaped)
		_ = chain.Wait()
	}()
	defer func() { <-reaped }()
	if _, err := io.ReadFull(r, make([]byte, 1)); err != nil {
		t.Fatalf("try %d: the chain wrote nothing: %v", try, err)
	}
	l, err := newLifeline(reaperArgv(), false)
	if err != nil {
		t.Fatalf("try %d: %v", try, err)
	}
	if err := l.give(pgid); err != nil {
		t.Fatalf("try %d: %v", try, errors.Join(err, l.release(false)))
	}
	if err := l.release(false); err != nil {
		t.Fatalf("try %d: %v", try, err)
	}
	drained := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, r)
		drained <- err
	}()
	upper := time.NewTimer(chainGone)
	defer upper.Stop()
	select {
	case err := <-drained:
		if err != nil {
			t.Errorf("try %d: reading the chain's pipe: %v", try, err)
		}
		return err == nil
	case <-upper.C:
		// The same pid in both lists is a process slow to exit; another is a chain that runs on.
		at := groupState(pgid)
		<-time.After(100 * time.Millisecond)
		t.Errorf("try %d: a process of the group %d still holds its pipe %v after the reaper's kills, want none left; its members then:\n%s\nand 100ms later:\n%s", try, pgid, chainGone, at, groupState(pgid))
		return false
	}
}
