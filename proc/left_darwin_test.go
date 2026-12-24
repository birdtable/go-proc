package proc

import (
	"bufio"
	"errors"
	"math"
	"os"
	"slices"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
)

// TestAProcessListedBeforeTheStopIsLeft: a worker that is in the program's group when the program
// exits, and is gone by the listing after the stop, reads Left true. The worker is the test's own
// child, put in the group by setpgid, and the row kills and reaps it in gap, between the listing
// before the stop and the stop, so the frozen listing holds only the program, unreaped. The row
// stands in for this case: on macOS a process whose exec is finishing as its parent exits is, for
// a moment after the stop lands, in no listing of the group (kern.proc.pgrp, proc_listpids, a kill
// of the group) though its pid answers a kill, and the frozen listing alone reads Left false. The
// moment comes about once in 2,000 runs of a program that starts a worker and exits, under load,
// too seldom for a row to wait on it; this row takes the frozen listing's miss as given and reads
// what the listing before the stop adds.
//
// What it costs when this fails: a caller that fails closed on a program that leaves work running
// is told nothing was left, once in some thousands of runs, while a worker runs on.
func TestAProcessListedBeforeTheStopIsLeft(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := prepare(t.Context(), Cmd{Path: "/bin/sh", Args: []string{"-c", "read x || :"}}, Bare())
	g, err := grouped(cmd, 0, drainWait, Limits{}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	cmd.Stdin = r
	if err := cmd.Start(); err != nil {
		_ = r.Close()
		t.Fatal(err)
	}
	_ = r.Close()
	worker := &process{Path: exe, Args: []string{exe, helperMode + "hold"}, SysProcAttr: &syscall.SysProcAttr{Setpgid: true, Pgid: cmd.Process.Pid}}
	if err := startTestProcess(worker); err != nil {
		_ = signalPid(syscall.Kill, -cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		t.Fatal(err)
	}
	reaped := false
	t.Cleanup(func() {
		if !reaped {
			_ = signalPid(syscall.Kill, worker.Process.Pid, syscall.SIGKILL)
			_ = worker.Wait()
		}
	})
	gapRan := 0
	g.gap = func() {
		gapRan++
		_ = signalPid(syscall.Kill, worker.Process.Pid, syscall.SIGKILL)
		_ = worker.Wait()
		reaped = true
	}
	_ = w.Close()
	var killed, waited error
	within(t, "the group's wait", func() { killed, waited = g.wait() })
	if killed != nil && !errors.Is(killed, os.ErrProcessDone) {
		t.Errorf("the group's kill: %v, want it killed or found gone", killed)
	}
	if waited != nil || !cmd.ProcessState.Success() {
		t.Errorf("a program that reads its input to the end: %v, %v, want its exit 0", waited, cmd.ProcessState)
	}
	if gapRan != 1 || !reaped {
		t.Fatalf("gap ran %d times and reaped the worker %v, want once and reaped", gapRan, reaped)
	}
	if !g.leftOver() {
		t.Errorf("a worker in the group at the program's exit, gone by the frozen listing: Left false, want true")
	}
}

// TestAMemberThatForksDuringTheEndIsFound: a worker in the program's group that forks a process
// during the group's end, after the listing before the stop and before the stop, leaves that
// process found: a listing of the end holds it, the group reads Left true, and it is killed with
// the group: the pipe each of the worker's processes writes to ends. The worker is the test's own late-fork helper, put in the group by setpgid, and gap
// asks it for the fork by SIGUSR1 and reads the new process's pid, so the fork lands where no
// listing before the stop can hold it. The new process holds while the test binary runs, so only
// the end's kill ends it.
//
// The new process is in the listings at the stop and at the kill, and the listing before the stop
// already holds the worker, so this row is green while either of those two listings runs; a row for
// each listing alone is TestAnEndReadsItsListing*.
//
// What it costs when this fails: an end that lists neither at the stop nor at the kill, or reads a
// table taken before the fork, misses a process the group made as it ended: a caller that fails
// closed is told nothing was left, and the process runs on outside every kill of its group.
func TestAMemberThatForksDuringTheEndIsFound(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := prepare(t.Context(), Cmd{Path: "/bin/sh", Args: []string{"-c", "read x || :"}}, Bare())
	g, err := grouped(cmd, 0, drainWait, Limits{}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	cmd.Stdin = r
	if err := cmd.Start(); err != nil {
		_ = r.Close()
		t.Fatal(err)
	}
	_ = r.Close()
	out, says, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.Close() })
	worker := &process{Path: exe, Args: []string{exe, helperMode + "late-fork", strconv.Itoa(os.Getpid())}, Stdout: says, SysProcAttr: &syscall.SysProcAttr{Setpgid: true, Pgid: cmd.Process.Pid}}
	err = startTestProcess(worker)
	_ = says.Close()
	if err != nil {
		_ = signalPid(syscall.Kill, -cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		t.Fatal(err)
	}
	br := bufio.NewReader(out)
	first, late := 0, 0
	t.Cleanup(func() {
		for _, pid := range []int{first, late, worker.Process.Pid} {
			if pid > 1 {
				_ = signalPid(syscall.Kill, pid, syscall.SIGKILL)
			}
		}
		_ = worker.Wait()
	})
	if first, err = strconv.Atoi(lines(t, br, 1)["grandchild"]); err != nil {
		t.Fatalf("the worker's grandchild line: %v", err)
	}
	gapRan := 0
	g.gap = func() {
		gapRan++
		if err := signalPid(syscall.Kill, worker.Process.Pid, syscall.SIGUSR1); err != nil {
			t.Errorf("the SIGUSR1 to the worker: %v", err)
			return
		}
		n, err := strconv.Atoi(lines(t, br, 1)["late"])
		if err != nil {
			t.Errorf("the worker's late line: %v", err)
		}
		late = n
	}
	_ = w.Close()
	var killed, waited error
	within(t, "the group's wait", func() { killed, waited = g.wait() })
	if killed != nil && !errors.Is(killed, os.ErrProcessDone) {
		t.Errorf("the group's kill: %v, want it killed or found gone", killed)
	}
	if waited != nil || !cmd.ProcessState.Success() {
		t.Errorf("a program that reads its input to the end: %v, %v, want its exit 0", waited, cmd.ProcessState)
	}
	if gapRan != 1 || late == 0 {
		t.Fatalf("gap ran %d times and read the fork %d, want once and a pid", gapRan, late)
	}
	if !slices.Contains(g.seen, late) {
		t.Errorf("a process the worker forked during the end, pid %d: in no listing of the end (%v), want it found", late, g.seen)
	}
	if !g.leftOver() {
		t.Errorf("a worker that forks during the end: Left false, want true")
	}
	drained(t, "the output of the worker and of each process it forked, which ends once every one has ended", br)
}

// ghost is the pid a row of an end's listings adds to one listing: a pid no process has, past
// macOS's highest, so no signal or table the end makes of it reaches a process.
const ghost = math.MaxInt32

// endListing runs a program that reads its input to the end and exits, in a group whose end adds
// ghost to its listing number at (the first is 1), and gives the group, once its wait is done, and
// how many listings the end made before the group's first SIGKILL. Those after it, which ask whether
// the kill missed a process (missed), are not counted. The program's group holds its exited leader
// alone, so every other listing finds nothing but it.
func endListing(t *testing.T, at int32) (*group, int32) {
	t.Helper()
	cmd := prepare(t.Context(), Cmd{Path: "/bin/sh", Args: []string{"-c", "read x || :"}}, Bare())
	g, err := grouped(cmd, 0, drainWait, Limits{}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var listings atomic.Int32
	var kill atomic.Bool
	g.list = func(pgid int) ([]member, error) {
		members, err := groupMembers(pgid)
		if !kill.Load() && listings.Add(1) == at {
			members = append(members, member{pid: ghost})
		}
		return members, err
	}
	send := g.signal
	g.signal = func(pid int, sig syscall.Signal) error {
		if pid == -cmd.Process.Pid && sig == syscall.SIGKILL {
			kill.Store(true)
		}
		return send(pid, sig)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = r
	err = cmd.Start()
	_ = r.Close()
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	var killed, waited error
	within(t, "the group's wait", func() { killed, waited = g.wait() })
	if killed != nil && !errors.Is(killed, os.ErrProcessDone) {
		t.Errorf("the group's kill: %v, want it killed or found gone", killed)
	}
	if waited != nil || !cmd.ProcessState.Success() {
		t.Fatalf("a program that reads its input to the end: %v, %v, want its exit 0", waited, cmd.ProcessState)
	}
	return g, listings.Load()
}

// TestAnEndReadsItsListingBeforeTheStop: a process only the end's first listing, before the stop,
// holds reads Left true, and the end lists three times before its kill, since the listing after the
// stop is not needed once the first found one.
//
// What it costs when this fails: an end that skips the listing before the stop misses a process
// whose exec was finishing as its parent exited, in no later listing, and a caller that fails closed
// is told nothing was left.
func TestAnEndReadsItsListingBeforeTheStop(t *testing.T) {
	t.Parallel()
	g, listings := endListing(t, 1)
	if !g.leftOver() || listings != 3 {
		t.Errorf("a process in the listing before the stop alone: Left %t over %d listings before the kill, want true over 3", g.leftOver(), listings)
	}
}

// TestAnEndReadsItsListingAtTheStop: a process only the end's listing at the stop holds is among
// those the end asks after its kill (seen), and the end lists four times before that kill.
//
// What it costs when this fails: a process that forked as the stop landed and was mid-exec at the
// kill is never asked after the kill, and runs on outside every kill of its group.
func TestAnEndReadsItsListingAtTheStop(t *testing.T) {
	t.Parallel()
	g, listings := endListing(t, 2)
	if !slices.Contains(g.seen, ghost) || g.leftOver() || listings != 4 {
		t.Errorf("a process in the listing at the stop alone: in seen %t, Left %t, over %d listings before the kill, want true, false, over 4", slices.Contains(g.seen, ghost), g.leftOver(), listings)
	}
}

// TestAnEndReadsItsListingAfterTheStop: a process only the end's listing after the stop holds,
// with the group frozen, reads Left true, and the end lists four times before its kill.
//
// What it costs when this fails: a process the group made once the listing before the stop was taken
// is not read as left, and a caller that fails closed is told nothing was left.
func TestAnEndReadsItsListingAfterTheStop(t *testing.T) {
	t.Parallel()
	g, listings := endListing(t, 3)
	if !g.leftOver() || slices.Contains(g.seen, ghost) || listings != 4 {
		t.Errorf("a process in the listing after the stop alone: Left %t, in seen %t, over %d listings before the kill, want true, false, over 4", g.leftOver(), slices.Contains(g.seen, ghost), listings)
	}
}

// TestAnEndReadsItsListingAtTheKill: a process only the end's listing at the kill holds is among
// those the end asks after its kill (seen), and the end lists four times before that kill.
//
// What it costs when this fails: a process that came out of an exec into the frozen group after the
// stop's listing is never asked after the kill, and runs on outside every kill of its group.
func TestAnEndReadsItsListingAtTheKill(t *testing.T) {
	t.Parallel()
	g, listings := endListing(t, 4)
	if !slices.Contains(g.seen, ghost) || g.leftOver() || listings != 4 {
		t.Errorf("a process in the listing at the kill alone: in seen %t, Left %t, over %d listings before the kill, want true, false, over 4", slices.Contains(g.seen, ghost), g.leftOver(), listings)
	}
}
