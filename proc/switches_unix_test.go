//go:build linux || darwin

package proc

import (
	"math"
	"os"
	"runtime"
	"testing"
	"time"
)

// settledTotal reads SwitchesOf(pid) until two reads a few milliseconds apart give the same Total, each
// with the process asleep (sleeping), at most 2000 times, and gives that Total: the process has stopped
// waking. The same Total alone does not say so: a child still starting, which waits for a processor on
// a busy system, makes no switch between two reads either, and makes the rest of its own after them.
func settledTotal(t *testing.T, pid int) uint64 {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	last := uint64(math.MaxUint64)
	for range 2000 {
		slept := sleeping(t, pid)
		s, err := SwitchesOf(pid)
		if err != nil || !s.TotalRead {
			t.Fatalf("SwitchesOf(%d) = %+v, %v, want Total read and no error", pid, s, err)
		}
		switch {
		case !slept:
			last = math.MaxUint64
		case s.Total == last:
			return last
		default:
			last = s.Total
		}
		<-tick.C
	}
	t.Fatalf("process %d was never asleep with a settled Total over 2000 reads", pid)
	return 0
}

// TestSwitchesOfASleepingChildBarelyRisesWhileAThreadOfThisProcessWakes: a child, /bin/sleep 300,
// is read by SwitchesOf until it is asleep and its Total settles, then one of this process's threads
// sleeps and wakes wakes times, and both are read again. The child's Total rises by at most 2 and
// this process's by at least wakes: the figure tells a process that sleeps through a window from
// one that wakes in it.
//
// What it costs when this fails: a caller that judges how often an idle process wakes reads a
// process asleep as one that wakes, or the reverse, and its control acts on the wrong one.
func TestSwitchesOfASleepingChildBarelyRisesWhileAThreadOfThisProcessWakes(t *testing.T) {
	t.Parallel()
	child := &process{Path: "/bin/sleep", Args: []string{"sleep", "300"}}
	if err := startTestProcess(child); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = endTestProcess(child) // the child may be gone already
		_ = child.Wait()          // a child killed exits with the signal's error
	})
	pid := child.Process.Pid
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	asleep := settledTotal(t, pid)
	own, err := SwitchesOf(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	wake()
	after, err := SwitchesOf(pid)
	if err != nil || !after.TotalRead || after.Total > asleep+2 {
		t.Errorf("SwitchesOf(a sleeping child) = %+v, %v after a settled Total of %d, want a rise of at most 2 and no error", after, err, asleep)
	}
	ownAfter, err := SwitchesOf(os.Getpid())
	if err != nil || ownAfter.Total < own.Total+wakes {
		t.Errorf("SwitchesOf(this process) = %+v, %v after %+v before %d wakes, want a rise of at least %d", ownAfter, err, own, wakes, wakes)
	}
}
