package proc

import (
	"fmt"
	"testing"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the test opens the run's program by its pid and reads its exit and creation time, by the calls Windows reads them with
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

// TestALaggingJobCountReadsLeftByWhatTheJobLists: each count of the run's job's active processes is
// one more than Windows gives, as a count that still holds a process that has ended is, at both of
// jobLeft's reads. A program that starts nothing gives Left false and Held nil: the listing read after
// the count holds nothing but the program, which has been waited for, so no process of the job
// runs. A program that leaves a worker running gives Left true, the worker Held's one entry, as
// without the lag. Each with and without Terminal, which gives the tree a console host that may end
// after the program, and is waited for.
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
