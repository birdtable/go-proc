//go:build linux || darwin

package proc

import (
	"os"
	"path/filepath"
	"strconv"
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
