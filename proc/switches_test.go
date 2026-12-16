//go:build linux || darwin || windows

package proc

import (
	"errors"
	"math"
	"os"
	"runtime"
	"testing"
	"time"
)

// wakes is how many times wake sleeps and wakes the calling thread.
const wakes = 200

// wake has the calling thread wait on a timer of a millisecond, and wake when it fires, wakes times.
// The caller locks its goroutine to its thread first, so each wait parks that thread in the system,
// a context switch of its own each time, and not the goroutine alone. The wait is what is measured,
// not a wait for some state, so no signal could stand in for it.
func wake() {
	for range wakes {
		<-time.After(time.Millisecond)
	}
}

// TestSwitchesOfRisesAsAThreadOfThisProcessSleepsAndWakes: with the test's goroutine locked to its
// thread, SwitchesOf of this process is read, the thread sleeps and wakes wakes times, and it is read
// again. Neither read is an error, Total is read both times, and it rises by at least wakes, as each
// sleep parks the thread once. On Linux Voluntary rises by at least wakes too, a sleep being a switch
// the thread asked for, and Involuntary is read both times. Other tests running beside it only add
// to the figures, a thread of theirs that ends included: Linux and macOS give this process totals
// that keep an ended thread's switches, and on Windows, whose sum would lose them, no test of this
// process ends a thread.
//
// What it costs when this fails: a caller that judges how often a process wakes by the change in its
// switches over a window reads a process that woke 200 times as one that never did, or reads one
// thread's count as the whole process's.
func TestSwitchesOfRisesAsAThreadOfThisProcessSleepsAndWakes(t *testing.T) {
	t.Parallel()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	before, err := SwitchesOf(os.Getpid())
	if err != nil || !before.TotalRead {
		t.Fatalf("SwitchesOf(this process) before the wakes = %+v, %v, want Total read and no error", before, err)
	}
	wake()
	after, err := SwitchesOf(os.Getpid())
	if err != nil || !after.TotalRead || after.Total < before.Total+wakes {
		t.Errorf("SwitchesOf(this process) = %+v, %v after %+v before %d wakes of one of its threads, want Total read, a rise of at least %d, and no error", after, err, before, wakes, wakes)
	}
	if splitRead && (!after.VoluntaryRead || !after.InvoluntaryRead || after.Voluntary < before.Voluntary+wakes) {
		t.Errorf("on Linux SwitchesOf(this process) = %+v after %+v before %d wakes, want Voluntary and Involuntary read and Voluntary up by at least %d", after, before, wakes, wakes)
	}
}

// TestSwitchesOfMarksTheFiguresTheSystemDoesNotCountUnread: SwitchesOf of this process reads Total
// on every system it reads; on Linux it reads Voluntary and Involuntary too, and Total is their sum;
// on macOS and Windows, which count no split, Voluntary and Involuntary are unread and 0.
//
// What it costs when this fails: a caller reads a split the system never gave as a process that made
// no switch of that kind, the zero stand-in Switches' Read fields exist to rule out.
func TestSwitchesOfMarksTheFiguresTheSystemDoesNotCountUnread(t *testing.T) {
	t.Parallel()
	s, err := SwitchesOf(os.Getpid())
	if err != nil || !s.TotalRead || s.Total == 0 {
		t.Fatalf("SwitchesOf(this process) = %+v, %v, want a Total read above 0 and no error", s, err)
	}
	split := splitRead
	if s.VoluntaryRead != split || s.InvoluntaryRead != split {
		t.Errorf("SwitchesOf(this process) = %+v, want VoluntaryRead and InvoluntaryRead %v", s, split)
	}
	switch {
	case split && s.Total != s.Voluntary+s.Involuntary:
		t.Errorf("SwitchesOf(this process) = %+v, want Total the sum of Voluntary and Involuntary", s)
	case !split && (s.Voluntary != 0 || s.Involuntary != 0):
		t.Errorf("SwitchesOf(this process) = %+v, want Voluntary and Involuntary 0 where unread", s)
	}
}

// TestSwitchesOfAPidNoProcessHasIsErrNoProcess: SwitchesOf of 0, -1, math.MaxInt32+1, and of a
// helper that has exited and been reaped, is ErrNoProcess with a zero Switches.
//
// What it costs when this fails: a caller reads a process that ended as one that sleeps and never
// wakes, or reads another pid's figures.
func TestSwitchesOfAPidNoProcessHasIsErrNoProcess(t *testing.T) {
	t.Parallel()
	child, err := helping("hold")
	if err != nil {
		t.Fatal(err)
	}
	pid := child.Process.Pid
	if err := endTestProcess(child); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait() // a helper killed exits with the signal's error
	past := int64(math.MaxInt32) + 1
	for _, pid := range []int{0, -1, int(past), pid} {
		if s, err := SwitchesOf(pid); !errors.Is(err, ErrNoProcess) || s != (Switches{}) {
			t.Errorf("SwitchesOf(%d) = %+v, %v, want a zero Switches and ErrNoProcess", pid, s, err)
		}
	}
}
