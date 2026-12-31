//go:build linux || darwin || windows

package proc

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

// exitNotice is how soon after a kill the Exit of the process killed arrives: the issue's bound.
const exitNotice = 100 * time.Millisecond

// idleCPU is the most CPU time this process may spend over idleFor while it watches idleCount
// processes, none of which exits: the Go runtime's own wakes, far below any loop that asks after
// each pid with no pause. A poll that pauses long enough to cost less than this passes: the test
// does not promise to catch it.
const (
	idleCount = 1000
	idleFor   = 10 * time.Second
	idleCPU   = 250 * time.Millisecond
)

// An idleCPU below leastCPULimit does not build: the difference is negative, which no uint holds.
const _ = uint(idleCPU - leastCPULimit)

// exitWatcher is a WatchExits whose context ends at the test's end, after which every Exit not yet
// received is drained and Exits is seen closed.
func exitWatcher(t *testing.T) (*ExitWatcher, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	w, err := WatchExits(ctx)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		for range w.Exits() {
		}
	})
	return w, cancel
}

// holdChild starts the test binary as the helper that holds, as a child of this process that the
// test reaps at its end.
func holdChild(t *testing.T) *process {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, helperMode+"hold") //nolint:gosec // G204: the test binary itself
	if err := startTestProcess(cmd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = endTestProcess(cmd)
		_ = cmd.Wait()
	})
	return cmd
}

// nextExit is the next Exit, failing the test where none comes within bound.
func nextExit(t *testing.T, w *ExitWatcher, bound time.Duration) Exit {
	t.Helper()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case e, ok := <-w.Exits():
		if !ok {
			t.Fatalf("Exits closed before an Exit came: %v", w.Err())
		}
		return e
	case <-timer.C:
		t.Fatalf("no Exit within %v", bound)
	}
	return Exit{}
}

func TestWatchExitsReportsAKilledChildWithin100ms(t *testing.T) { //nolint:paralleltest // serial: its bound is 100 ms of wall time from the kill, which parallel tests' load would stretch
	w, _ := exitWatcher(t)
	cmd := holdChild(t)
	pid := cmd.Process.Pid
	if err := w.Add(pid); err != nil {
		t.Fatal(err)
	}
	if err := endTestProcess(cmd); err != nil {
		t.Fatal(err)
	}
	e := nextExit(t, w, exitNotice)
	if e.PID != pid || e.Err != nil {
		t.Fatalf("got %+v, want process %d's exit with no error", e, pid)
	}
	if born, err := StartOf(pid); err == nil && !e.Born.Equal(born) {
		t.Fatalf("the Exit's Born is %v, the process's start %v", e.Born.Time(), born.Time())
	}
}

func TestWatchExitsReportsOneAlreadyExitedAtOnce(t *testing.T) { //nolint:paralleltest // serial: at once is within 100 ms of wall time, which parallel tests' load would stretch
	w, _ := exitWatcher(t)

	// Reaped: no process has the pid.
	cmd := holdChild(t)
	pid := cmd.Process.Pid
	if err := endTestProcess(cmd); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if err := w.Add(pid); err != nil {
		t.Fatal(err)
	}
	if e := nextExit(t, w, exitNotice); e.PID != pid || !errors.Is(e.Err, ErrNoProcess) {
		t.Fatalf("a reaped child: got %+v, want process %d with ErrNoProcess", e, pid)
	}

	// Exited, not reaped: a zombie on Unix, a process a handle holds on Windows.
	cmd = holdChild(t)
	pid = cmd.Process.Pid
	if err := endTestProcess(cmd); err != nil {
		t.Fatal(err)
	}
	untilExited(t, pid)
	if err := w.Add(pid); err != nil {
		t.Fatal(err)
	}
	// Windows reads a process that has exited as no process, as StartOf does.
	if e := nextExit(t, w, exitNotice); e.PID != pid || exitedIsNoProcess != errors.Is(e.Err, ErrNoProcess) || (!exitedIsNoProcess && e.Err != nil) {
		t.Fatalf("an exited child not reaped: got %+v, want process %d's exit, matching ErrNoProcess where an exited process reads as none (%v)", e, pid, exitedIsNoProcess)
	}
}

func TestWatchExitsIdleCostsNoCPU(t *testing.T) { //nolint:paralleltest // serial: it reads this process's whole CPU time, which every parallel test spends
	w, _ := exitWatcher(t)
	cmds := make([]*process, 0, idleCount)
	t.Cleanup(func() {
		for _, c := range cmds {
			_ = endTestProcess(c)
			_ = c.Wait()
		}
	})
	for range idleCount {
		c := startIdleChild(t)
		cmds = append(cmds, c)
		if err := w.Add(c.Process.Pid); err != nil {
			t.Fatal(err)
		}
	}
	runtime.GC()
	before, err := OwnCPU()
	if err != nil {
		t.Fatal(err)
	}
	<-time.After(idleFor)
	after, err := OwnCPU()
	if err != nil {
		t.Fatal(err)
	}
	if spent := after - before; spent > idleCPU {
		t.Fatalf("watching %d processes, none exiting, cost %v of CPU over %v, above %v", idleCount, spent, idleFor, idleCPU)
	}
	select {
	case e := <-w.Exits():
		t.Fatalf("an Exit while none was killed: %+v", e)
	default:
	}
	// One Exit for each, once killed.
	want := map[int]bool{}
	for _, c := range cmds {
		want[c.Process.Pid] = true
		if err := endTestProcess(c); err != nil {
			t.Fatal(err)
		}
	}
	for len(want) > 0 {
		e := nextExit(t, w, longEnough)
		if !want[e.PID] || e.Err != nil {
			t.Fatalf("got %+v, not the exit of a process watched and not yet reported", e)
		}
		delete(want, e.PID)
	}
}

func TestWatchExitsReusedPidIsAnErrorNotAnExit(t *testing.T) {
	t.Parallel()
	cmd := holdChild(t)
	pid := cmd.Process.Pid
	self, err := StartOf(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}

	// AddBorn given a start the process at the pid does not have.
	w, _ := exitWatcher(t)
	if err := w.AddBorn(pid, self); err != nil {
		t.Fatal(err)
	}
	if e := nextExit(t, w, longEnough); e.PID != pid || !errors.Is(e.Err, ErrReused) || !e.Born.Equal(self) {
		t.Fatalf("AddBorn of another start: got %+v, want process %d with ErrReused and the start given", e, pid)
	}

	// The pid given again between Add's two reads of its start.
	w2, _ := exitWatcher(t)
	born, err := StartOf(pid)
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	w2.start = func(int) (Born, error) {
		reads++
		if reads == 1 {
			return born, nil
		}
		return self, nil
	}
	if err := w2.Add(pid); err != nil {
		t.Fatal(err)
	}
	if e := nextExit(t, w2, longEnough); e.PID != pid || !errors.Is(e.Err, ErrReused) {
		t.Fatalf("a pid given again during Add: got %+v, want process %d with ErrReused", e, pid)
	}
	// Its watch ended: the process's kill gives no Exit, and the pid may be added again.
	w2.start = StartOf
	if err := endTestProcess(cmd); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if err := w2.Add(pid); err != nil {
		t.Fatal(err)
	}
	if e := nextExit(t, w2, longEnough); e.PID != pid || !errors.Is(e.Err, ErrNoProcess) {
		t.Fatalf("after the reuse, the killed pid added again: got %+v, want process %d with ErrNoProcess", e, pid)
	}
}

func TestWatchExitsRefusals(t *testing.T) {
	t.Parallel()
	ended, cancel := context.WithCancelCause(t.Context())
	cause := errors.New("ended before")
	cancel(cause)
	if _, err := WatchExits(ended); !errors.Is(err, cause) {
		t.Fatalf("WatchExits of an ended context: got %v, want its cause", err)
	}

	w, stop := exitWatcher(t)
	for _, pid := range []int{0, -1, 1 << 40} {
		if err := w.Add(pid); err != nil {
			t.Fatal(err)
		}
		if e := nextExit(t, w, longEnough); e.PID != pid || !errors.Is(e.Err, ErrNoProcess) {
			t.Fatalf("pid %d: got %+v, want ErrNoProcess", pid, e)
		}
	}
	cmd := holdChild(t)
	if err := w.Add(cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	if err := w.Add(cmd.Process.Pid); err == nil {
		t.Fatal("a pid watched already was added again")
	}
	// The zero Born is no start: AddBorn refuses it, and queues no Exit.
	if err := w.AddBorn(os.Getpid(), Born{}); err == nil {
		t.Fatal("AddBorn of the zero Born was taken")
	}
	if err := w.Add(0); err != nil {
		t.Fatal(err)
	}
	if e := nextExit(t, w, longEnough); e.PID != 0 {
		t.Fatalf("AddBorn of the zero Born: got %+v, want no Exit before pid 0's", e)
	}
	stop()
	for range w.Exits() {
	}
	if !errors.Is(w.Err(), context.Canceled) {
		t.Fatalf("Err after the context's end: got %v, want context.Canceled", w.Err())
	}
	if err := w.Add(os.Getpid()); err == nil {
		t.Fatal("a watcher that has ended took a pid")
	}
}

func TestWatchExitsAPidThatAnswersButIsReadAsNoneIsRefused(t *testing.T) {
	t.Parallel()
	cmd := holdChild(t)
	pid := cmd.Process.Pid
	born, err := StartOf(pid)
	if err != nil {
		t.Fatal(err)
	}

	// Read as none twice, though it answers, as a process whose exec is finishing on macOS: refused.
	w, _ := exitWatcher(t)
	w.start = func(int) (Born, error) { return Born{}, errNoProcess }
	w.execWindow = func(int) bool { return true }
	if err := w.Add(pid); err == nil || errors.Is(err, ErrNoProcess) {
		t.Fatalf("a pid that answers and is read as none: got %v, want a refusal not matching ErrNoProcess", err)
	}
	if err := w.Add(0); err != nil {
		t.Fatal(err)
	}
	if e := nextExit(t, w, longEnough); e.PID != 0 {
		t.Fatalf("a pid that answers and is read as none: got %+v, want no Exit before pid 0's", e)
	}

	// Read as none once and then read, as once the kill has waited the exec out: watched.
	w2, _ := exitWatcher(t)
	reads := 0
	w2.start = func(p int) (Born, error) {
		reads++
		if reads == 1 {
			return Born{}, errNoProcess
		}
		return StartOf(p)
	}
	w2.execWindow = func(int) bool { return true }
	if err := w2.Add(pid); err != nil {
		t.Fatal(err)
	}
	if err := endTestProcess(cmd); err != nil {
		t.Fatal(err)
	}
	if e := nextExit(t, w2, longEnough); e.PID != pid || e.Err != nil || !e.Born.Equal(born) {
		t.Fatalf("a pid read once its exec is through, then killed: got %+v, want process %d's exit with no error", e, pid)
	}
}
