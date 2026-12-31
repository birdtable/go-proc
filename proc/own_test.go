//go:build (unix && !aix && !netbsd) || windows

package proc

import (
	"runtime"
	"testing"
	"time"
)

// spinFor is the CPU time a thread of the test spins for, by its own thread's clock.
const spinFor = 200 * time.Millisecond

// leastCPULimit is the least CPU time a test may set as a limit on what OwnCPU or a thread's clock
// reads: six of the 15.625 ms ticks at which Windows charges both, rounded up. A whole tick goes to
// what runs as the tick comes, however short the run, so under a finer limit a few short wakes
// decide the test. A limit held against it at compile time, as idleCPU is, does not build below it
// on any system.
const leastCPULimit = 100 * time.Millisecond

// spin spins the calling thread on arithmetic until the system's CPU clock of that thread alone has
// counted spinFor since its first read, and gives what the clock counted. The caller locks its
// goroutine to its thread first, so the clock read is that of the thread that spins.
func spin() (time.Duration, error) {
	start, err := threadCPU()
	if err != nil {
		return 0, err
	}
	spent := time.Duration(0)
	x := uint64(1)
	for spent < spinFor {
		for range 1 << 16 {
			x = x*6364136223846793005 + 1442695040888963407
		}
		now, err := threadCPU()
		if err != nil {
			return 0, err
		}
		spent = now - start
	}
	runtime.KeepAlive(x)
	return spent, nil
}

// TestOwnCPURisesByWhatOneOfItsThreadsSpends: with the test's goroutine locked to its thread, OwnCPU
// is read, the thread spins on arithmetic until the system's CPU clock of that thread alone has
// counted spinFor, and OwnCPU is read again. Neither read is an error, and the second is at least the
// first plus three quarters of what the thread's clock counted, read inside the two: the thread is
// one of the process's own, so all its time is in the figure, and the quarter is room for the
// scheduler's tick, at which Windows charges both figures. Other tests running beside it only add
// to the figure. The systems are those whose thread clock the test reads: every Unix that x/sys gives
// CLOCK_THREAD_CPUTIME_ID and clock_gettime on, and Windows by GetThreadTimes.
//
// What it costs when this fails: a caller that bills or bounds its own work by OwnCPU reads less
// than it spent, as the user or the system half alone, or no CPU time at all, and its own work reads
// as idle.
func TestOwnCPURisesByWhatOneOfItsThreadsSpends(t *testing.T) {
	t.Parallel()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	before, err := OwnCPU()
	if err != nil {
		t.Fatalf("OwnCPU() before the spin: %v, want no error", err)
	}
	spent, err := spin()
	if err != nil {
		t.Fatalf("the thread's CPU clock: %v", err)
	}
	after, err := OwnCPU()
	if err != nil || after-before < spent*3/4 {
		t.Errorf("OwnCPU() = %v, %v after %v before a spin of %v by the thread's clock, want no error and a rise of at least %v", after, err, before, spent, spent*3/4)
	}
}
