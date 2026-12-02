package proc

import (
	"bufio"
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the test opens the run's program by its pid and reads its exit and creation time, and its console host for its end, by the calls Windows reads them with
)

// TestTheLeadersPidNamesTheLeaderUntilItsJobIsRead: once the child's wait has returned, and the
// leader has closed its handle of the child, the child's pid still opens the child, ended, with its
// creation time, as the group holds a handle of it until the job is closed. Windows reuses no pid
// while a handle of its process is open.
//
// What it costs when this fails: the child's pid is free once its wait returns, so a process of the
// job that takes it is read as the leader, which jobLeft passes over, and a job that holds it alone
// reads Left false with that process running.
func TestTheLeadersPidNamesTheLeaderUntilItsJobIsRead(t *testing.T) {
	t.Parallel()
	cmd := prepare(t.Context(), helperCmd(t, "write", "0", "0", "exit"), Bare())
	g, err := grouped(cmd, 0, drainWait, Limits{}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.stop() })
	if err := g.start(t.Context()); err != nil {
		t.Fatal(err)
	}
	var byPid, held, unused windows.Filetime
	var read error
	if err := g.leader.withHandle(func(h windows.Handle) {
		read = windows.GetProcessTimes(h, &held, &unused, &unused, &unused)
	}); err != nil || read != nil {
		t.Fatalf("reading the child's creation time: %v, %v", err, read)
	}
	if err := g.reap(); err != nil {
		t.Fatal(err)
	}
	if g.pinned == 0 {
		t.Fatal("the group holds no handle of the child")
	}
	pid := uint32(g.leader.Pid())
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		t.Fatalf("the child's pid %d, after its wait: %v, want it to open the child, ended", pid, err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		t.Fatal(err)
	}
	if err := windows.GetProcessTimes(h, &byPid, &unused, &unused, &unused); err != nil {
		t.Fatal(err)
	}
	if code != 0 || byPid != held {
		t.Errorf("the child's pid %d opens a process that exited %d, created %v, want the child, which exited 0, created %v", pid, code, byPid.Nanoseconds(), held.Nanoseconds())
	}
}

// TestAConsoleHostThatHasEndedIsNotLeftWhileTheJobStillListsIt: a program on a console of its own, as
// a run without Terminal has it, gets a console host in its job. jobLeft's view opens the host while
// it runs, and the program ends within the host's wait, so the host ends within it too. The job's
// count and its listing after the wait are each one that still holds the host, as each may for a
// while after its handle is signalled: the count at least one, and the listing the one read while
// the host ran. The view reads Left false and Held nil, as the host's own handle, which it holds
// open, says it has ended.
//
// What it costs when this fails: a tree that has finished reads Left true, Held naming its console
// host not-ended, before the host's wait could run out, whenever the job still holds the host as its
// wait returns, so a caller that fails closed on Left refuses a run that left nothing.
func TestAConsoleHostThatHasEndedIsNotLeftWhileTheJobStillListsIt(t *testing.T) {
	t.Parallel()
	in, feed, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	echo, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _, _, _ = in.Close(), feed.Close(), echo.Close(), out.Close() })
	cmd := prepare(t.Context(), helperCmd(t, "stdin"), Bare())
	cmd.Stdin, cmd.Stdout = in, out
	g, err := grouped(cmd, 0, drainWait, Limits{}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.stop() })
	if err := g.start(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, _ = in.Close(), out.Close()
	// The line back says the program runs, so its console, and the console's host, are made.
	if _, err := feed.WriteString("ran\n"); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(echo).ReadString('\n'); line != "ran\n" {
		t.Fatalf("the program gave back %q, %v, want the line it was given", line, err)
	}
	leader := g.leader.Pid()
	pids, err := listed(g.job)
	if err != nil {
		t.Fatal(err)
	}
	var host windows.Handle
	hostPid := 0
	for _, pid := range pids {
		if pid == leader {
			continue
		}
		h, image, err := consoleHost(pid)
		if err != nil || host != 0 {
			t.Fatalf("the job lists %v, the program %d: process %d is %q, %v, want the program and one console host", pids, leader, pid, image, err)
		}
		host, hostPid = h, pid
	}
	if host == 0 {
		t.Fatalf("the job lists %v, the program %d, and no console host", pids, leader)
	}
	defer func() { _ = windows.CloseHandle(host) }()
	// The view is jobLeft's, but its wait ends the program first, once the host has been opened for
	// its end while it runs, each listing after its first is the one read while the host ran, and
	// each count after the wait holds at least the host.
	view := jobViewOf(g.job, 0)
	waited := false
	live := view.live
	view.live = func() (int, error) {
		n, err := live()
		if waited {
			n = max(n, 1)
		}
		return n, err
	}
	lists := 0
	view.listed = func() ([]int, error) {
		lists++
		if lists > 1 {
			return pids, nil
		}
		return listed(g.job)
	}
	wait := view.wait
	view.wait = func(hs []windows.Handle) error {
		if len(hs) != 1 {
			t.Fatalf("jobLeft's view waits for %d processes, want the console host alone", len(hs))
		}
		if err := feed.Close(); err != nil {
			t.Fatal(err)
		}
		if ev, err := windows.WaitForSingleObject(host, uint32(exitsWithin/time.Millisecond)); ev != windows.WAIT_OBJECT_0 {
			t.Fatalf("the console host %d, its program's stdin closed: wait %#x, %v, want it ended", hostPid, ev, err)
		}
		waited = true
		return wait(hs)
	}
	left, held := view.left(leader)
	if err := g.reap(); err != nil {
		t.Fatal(err)
	}
	if lists < 2 {
		t.Fatalf("jobLeft's view read the job's listing %d times, want at least once before the host's wait and once after", lists)
	}
	if left || held != nil {
		t.Errorf("the job lists %v, the program %d and its console host %d ended, its count after the wait at least one: Left %v, Held %+v, want Left false and Held nil", pids, leader, hostPid, left, held)
	}
}

// TestALaggingJobCountReadsLeftByWhatTheJobLists: the first two counts of the run's job's active
// processes are one more than Windows gives, as a count that still holds a process that has ended
// is for a while. A program that starts nothing gives Left false and Held nil: the listing, read
// again with the count while it holds fewer processes, holds nothing but the program, which has
// been waited for, once the count does, so no process of the job runs. A program that leaves a
// worker running gives Left true, the worker Held's one entry, as without the lag. Each with and
// without Terminal, which gives the tree a console host that may end after the program, and is
// waited for.
//
// What it costs when this fails: a run whose program starts nothing reads Left true, Held naming
// nothing, at the instant its job's count lags behind its listing, as a loaded machine has it, so a
// caller that fails closed on Left refuses a run that left nothing; or, for the worker, a program
// that leaves work running reads Left false.
func TestALaggingJobCountReadsLeftByWhatTheJobLists(t *testing.T) {
	t.Parallel()
	for _, r := range []struct {
		name string
		args []string
		want bool
	}{
		{"a program that leaves a worker running", []string{"leave"}, true},
		{"a program that starts nothing", []string{"write", "0", "0", "exit"}, false},
	} {
		for _, terminal := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, Terminal %v", r.name, terminal), func(t *testing.T) {
				t.Parallel()
				c := helperCmd(t, r.args[0], r.args[1:]...)
				c.Terminal = terminal
				c.seam = &seams{countLag: 1}
				res, err := Run(t.Context(), c)
				if err != nil || res.Code != 0 {
					t.Fatalf("%s: %v, Code %d, stderr %q, want exit 0", r.name, err, res.Code, res.Stderr)
				}
				if res.Left != r.want || !heldTheWorker(res, c.Path) {
					t.Errorf("%s, its job's count one high: Left %v, Held %+v, want Left %v, Held nil where Left is false and the worker alone where it is true", r.name, res.Left, res.Held, r.want)
				}
			})
		}
	}
}
