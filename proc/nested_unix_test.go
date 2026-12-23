//go:build linux || darwin

package proc

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// nestedRun runs, by Run with a Timeout of three seconds and grace, the helper run-nested, which runs
// spawn-pid how by a Run of its own, nested in this run's tree, whose program starts pid-file how: a
// grandchild of the nested run. It gives the grandchild's pid, read once this Run has returned.
func nestedRun(t *testing.T, how string, grace time.Duration) int {
	t.Helper()
	file := filepath.Join(t.TempDir(), "pid")
	c := helperCmd(t, "run-nested", file, how, strconv.Itoa(os.Getpid()))
	c.Timeout, c.Grace = 3*time.Second, grace
	res, err := Run(t.Context(), c)
	if !endedWith(err, WhyDeadline) {
		t.Fatalf("Run = %+v, %v, want it ended by its Timeout", res, err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("the grandchild wrote no pid in the 3 s: %v", err)
	}
	pid, err := strconv.Atoi(string(b))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// nestedEnded is whether process pid has ended, given endSettle to: Run has returned by then, so it
// should already have.
func nestedEnded(t *testing.T, pid int) bool {
	t.Helper()
	end, err := processEnd(pid)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-end:
		return true
	case <-time.After(endSettle):
		return false
	}
}

// TestARunsTimeoutEndsARunNestedInItsTree: a run whose program runs a nested Run, whose program's
// child holds, ended by its Timeout with no Grace, has ended that grandchild once Run returns. The
// nested run's group is not the outer run's, so a kill of the outer group alone leaves it to its
// end, reparented to init; the kill reads the tree first and ends it whole.
func TestARunsTimeoutEndsARunNestedInItsTree(t *testing.T) {
	t.Parallel()
	if pid := nestedRun(t, "-", 0); !nestedEnded(t, pid) {
		t.Errorf("the nested run's grandchild %d runs on after the outer Run returned", pid)
	}
}

// TestARunsTimeoutEndsAGrandchildThatCalledSetsid: as TestARunsTimeoutEndsARunNestedInItsTree, with
// the grandchild in a session of its own, which it took while its parent lived.
func TestARunsTimeoutEndsAGrandchildThatCalledSetsid(t *testing.T) {
	t.Parallel()
	if pid := nestedRun(t, "setsid", 0); !nestedEnded(t, pid) {
		t.Errorf("the grandchild %d that called setsid runs on after the outer Run returned", pid)
	}
}

// TestARunsTimeoutWithAGraceKillsANestedGrandchildThatIgnoresTerm: with a Grace of one second, a
// grandchild of the nested run that ignores SIGTERM is killed once the grace has passed, and has
// ended once Run returns.
func TestARunsTimeoutWithAGraceKillsANestedGrandchildThatIgnoresTerm(t *testing.T) {
	t.Parallel()
	if pid := nestedRun(t, "ignore-term", time.Second); !nestedEnded(t, pid) {
		t.Errorf("the grandchild %d that ignores SIGTERM runs on after the outer Run returned", pid)
	}
}

// readPid reads the pid a pid-file helper wrote to file.
func readPid(t *testing.T, file string) int {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("no pid was written: %v", err)
	}
	pid, err := strconv.Atoi(string(b))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

// TestARunsGraceEndKillsAChildAMemberStartedInItsOwnSessionDuringTheGrace: a run with a Grace whose
// group holds a member that ignores SIGTERM and, at it, starts a child in a session of its own, has
// ended that child once Run returns: the tree is read again before the group's SIGKILL, while the
// member, the child's parent, still runs.
func TestARunsGraceEndKillsAChildAMemberStartedInItsOwnSessionDuringTheGrace(t *testing.T) {
	t.Parallel()
	file, binary := filepath.Join(t.TempDir(), "pid"), strconv.Itoa(os.Getpid())
	c := helperCmd(t, "group-of", binary, "term-spawn", file, binary)
	c.Timeout, c.Grace = 2*time.Second, 2*time.Second
	if _, err := Run(t.Context(), c); !endedWith(err, WhyDeadline) {
		t.Fatalf("Run = %v, want it ended by its Timeout", err)
	}
	if pid := readPid(t, file); !nestedEnded(t, pid) {
		t.Errorf("the child %d a member started in its own session during the Grace runs on after Run returned", pid)
	}
}

// TestARunsGroupMemberGetsOneSIGTERM: a member of the run's own group, with a Grace, is sent one
// SIGTERM, the group's, not a second one by its pid.
func TestARunsGroupMemberGetsOneSIGTERM(t *testing.T) {
	t.Parallel()
	file, binary := filepath.Join(t.TempDir(), "terms"), strconv.Itoa(os.Getpid())
	c := helperCmd(t, "group-of", binary, "term-count", file, binary)
	c.Timeout, c.Grace = 2*time.Second, time.Second
	if _, err := Run(t.Context(), c); !endedWith(err, WhyDeadline) {
		t.Fatalf("Run = %v, want it ended by its Timeout", err)
	}
	if b, err := os.ReadFile(file); string(b) != "term\n" || err != nil {
		t.Errorf("the member wrote %q (%v) for its SIGTERMs, want one line", b, err)
	}
}

// errStandInRead is a stand-in read of the proc mount that fails.
var errStandInRead = errors.New("a stand-in read of the proc mount failed")

// TestARunsFailedReadOfItsTreeIsItsError: a run whose read of its tree at the kill fails returns that
// failure in its error, beside its Timeout's.
func TestARunsFailedReadOfItsTreeIsItsError(t *testing.T) {
	t.Parallel()
	c := helperCmd(t, "hold")
	c.Timeout, c.seam = time.Second, &seams{procs: func(func(procRoot) error) error { return errStandInRead }}
	if _, err := Run(t.Context(), c); !errors.Is(err, errStandInRead) || !endedWith(err, WhyDeadline) {
		t.Errorf("Run = %v, want the Timeout's end and the failed read", err)
	}
}

// lookedAt runs, by Run with a Timeout of three seconds, the helper run-nested, as nestedRun does,
// with last standing in for read n of its tree, or for none where n is 0, and gives what Run gave
// and how many reads it made. The last read is the look at whether a nested process is still alive
// (nestedLeft), after every read that finds or signals one.
func lookedAt(t *testing.T, n int, last func(act func(procRoot) error) error) (res Result, reads int, err error) {
	t.Helper()
	c := helperCmd(t, "run-nested", filepath.Join(t.TempDir(), "pid"), "-", strconv.Itoa(os.Getpid()))
	c.Timeout = 3 * time.Second
	c.seam = &seams{procs: func(act func(procRoot) error) error {
		if reads++; reads == n {
			return last(act)
		}
		return withProcs(act)
	}}
	res, err = Run(t.Context(), c)
	if !endedWith(err, WhyDeadline) {
		t.Fatalf("Run = %+v, %v, want it ended by its Timeout", res, err)
	}
	return res, reads, err
}

// TestARunThatCannotLookAtWhatItsKillReachedIsLeft: a run ended by its Timeout, whose kill read a
// nested run's processes and whose later look at whether one is alive fails, has Left true and the
// failed read in its error. The same run with every read passing, the control, has Left false, and
// so has one whose look was made and whose mount then failed to close.
//
// What it costs when this fails: a caller that reads Left false takes a tree nobody looked at for one
// that has ended, and starts on what a process of it still holds.
func TestARunThatCannotLookAtWhatItsKillReachedIsLeft(t *testing.T) {
	t.Parallel()
	res, n, err := lookedAt(t, 0, nil)
	if res.Left || errors.Is(err, errStandInRead) || n < 2 {
		t.Fatalf("Run with every read passing: Left %v, %d reads, %v, want Left false and at least the kill's read and the look", res.Left, n, err)
	}
	res, reads, err := lookedAt(t, n, func(func(procRoot) error) error { return errStandInRead })
	if !res.Left || !errors.Is(err, errStandInRead) || reads != n {
		t.Errorf("Run whose look failed: Left %v, %d reads, %v, want Left true, %d reads and the failed read", res.Left, reads, err, n)
	}
	res, reads, err = lookedAt(t, n, func(act func(procRoot) error) error { return errors.Join(withProcs(act), errStandInRead) })
	if res.Left || reads != n {
		t.Errorf("Run whose look was made and whose mount failed to close: Left %v, %d reads, %v, want Left false and %d reads", res.Left, reads, err, n)
	}
}

// TestARunThatCannotReadTheMountAtItsKillKillsInItsWait: a run ended by its Timeout, whose read of the
// proc mount passes as its tree is first read and fails at each signal to it, kills its nested run's
// grandchild in the wait after them, once the mount reads: Left is false, the grandchild has ended,
// and the failed read is in the error.
//
// What it costs when this fails: a nested run's process that no kill was sent to runs on, though the
// mount could be read again in time.
func TestARunThatCannotReadTheMountAtItsKillKillsInItsWait(t *testing.T) {
	t.Parallel()
	_, n, err := lookedAt(t, 0, nil)
	if n < 3 {
		t.Fatalf("Run with every read passing: %d reads, %v, want the first, one for the kill and the look", n, err)
	}
	file := filepath.Join(t.TempDir(), "pid")
	c := helperCmd(t, "run-nested", file, "-", strconv.Itoa(os.Getpid()))
	c.Timeout = 3 * time.Second
	reads := 0
	c.seam = &seams{procs: func(act func(procRoot) error) error {
		if reads++; reads > 1 && reads < n {
			return errStandInRead
		}
		return withProcs(act)
	}}
	res, err := Run(t.Context(), c)
	if pid := readPid(t, file); res.Left || !endedWith(err, WhyDeadline) || !errors.Is(err, errStandInRead) || !nestedEnded(t, pid) {
		t.Errorf("Run: Left %v, %v; want Left false, its Timeout's end, the failed read, and the grandchild %d ended", res.Left, err, pid)
	}
}

// unreadRun runs, by Run with a Timeout of three seconds, the helper run-nested, as nestedRun does,
// with the first fails reads of whether the nested grandchild is alive, or each where fails is below
// 0, failing with errStandInEntry. It gives what Run gave, and the grandchild's pid.
func unreadRun(t *testing.T, fails int64) (res Result, pid int, err error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "pid")
	c := helperCmd(t, "run-nested", file, "-", strconv.Itoa(os.Getpid()))
	c.Timeout = 3 * time.Second
	var reads atomic.Int64
	c.seam = &seams{entry: func(r procRoot, p int) (tabEntry, error) {
		b, err := os.ReadFile(file)
		if err == nil && string(b) == strconv.Itoa(p) {
			if n := reads.Add(1); fails < 0 || n <= fails {
				return tabEntry{}, errStandInEntry
			}
		}
		return processEntry(r, p)
	}}
	res, err = Run(t.Context(), c)
	if !endedWith(err, WhyDeadline) {
		t.Fatalf("Run = %+v, %v, want it ended by its Timeout", res, err)
	}
	return res, readPid(t, file), err
}

// TestARunWithANestedProcessItCannotReadIsLeft: a run ended by its Timeout, whose nested run's
// grandchild cannot be read at the kill nor after it, has Left true and the read's error, and the
// grandchild was sent nothing: it runs on, until this test ends it by EndTree. The controls: one
// whose read fails at the kill alone is killed at the group's stop, one whose read fails at both is
// asked again in the wait after them and killed there, and one whose reads all pass is killed, each
// with Left false and no such error.
//
// What it costs when this fails: a caller out of file descriptors reads Left false, and starts on
// what a process nobody signalled still holds; or a process whose read failed for a moment is left
// running.
func TestARunWithANestedProcessItCannotReadIsLeft(t *testing.T) {
	t.Parallel()
	for name, fails := range map[string]int64{"each read passes": 0, "the first read fails": 1, "the kill's and the stop's reads fail": 2} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res, pid, err := unreadRun(t, fails)
			if res.Left || errors.Is(err, errStandInEntry) || !nestedEnded(t, pid) {
				t.Errorf("Run: Left %v, %v; want Left false, no failed read, and the grandchild %d ended", res.Left, err, pid)
			}
		})
	}
	t.Run("no read passes", func(t *testing.T) {
		t.Parallel()
		res, pid, err := unreadRun(t, -1)
		if !res.Left || !errors.Is(err, errStandInEntry) {
			t.Errorf("Run: Left %v, %v; want Left true and the failed read", res.Left, err)
		}
		end, err := EndTree(pid, 0)
		if _, sent := signalledHas(end, pid); !sent || err != nil {
			t.Errorf("EndTree of the grandchild %d = %+v, %v; want it to have run on until now", pid, end, err)
		}
	})
}

// TestARunsReadOfItsTreeThatFailsOnceIsReadAgain: a run with a Grace, whose program ignores SIGTERM,
// whose read of its tree fails at the kill's first signal reads it again before its SIGKILL, and so has ended its nested run's
// grandchild once it returns; the failure is in its error.
func TestARunsReadOfItsTreeThatFailsOnceIsReadAgain(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "pid")
	c := helperCmd(t, "run-nested-ignoring", file, "-", strconv.Itoa(os.Getpid()))
	failed := false
	c.Timeout, c.Grace = 3*time.Second, time.Second
	c.seam = &seams{procs: func(act func(procRoot) error) error {
		if !failed {
			failed = true
			return errStandInRead
		}
		return withProcs(act)
	}}
	if _, err := Run(t.Context(), c); !errors.Is(err, errStandInRead) {
		t.Errorf("Run = %v, want the failed read in its error", err)
	}
	if pid := readPid(t, file); !nestedEnded(t, pid) {
		t.Errorf("the nested run's grandchild %d runs on after the outer Run returned", pid)
	}
}
