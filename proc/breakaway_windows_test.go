//go:build windows

package proc

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the tests read a job's limits, a process's class and its end, by the calls Windows makes and reads them with
)

// limitFlags gives job's limit flags.
func limitFlags(t *testing.T, job windows.Handle) uint32 {
	t.Helper()
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := queryJob(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil { //nolint:gosec // G103: the job call reads the struct Windows defines, by its address and size
		t.Fatal(err)
	}
	return info.BasicLimitInformation.LimitFlags
}

// TestABreakawayRunsJobLetsGoOnlyWhatAsks: the job of a run with Breakaway is set to kill its
// processes when it closes and to let go one that asks to leave, and never one that does not ask,
// and it is still so once the run has started and its memory limit has been set over the first
// limits.
//
// What it costs when this fails: every process a program starts leaves its run in silence and
// outlives it, the run's kill no longer ends the ones that stayed, or a program that was to leave is
// refused once the limits are set again.
func TestABreakawayRunsJobLetsGoOnlyWhatAsks(t *testing.T) {
	t.Parallel()
	cmd := prepare(t.Context(), helperCmd(t, "write", "0", "0", "exit"), Bare())
	g, err := grouped(cmd, 0, drainWait, Limits{TreeMemory: treeLimit}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.stop() })
	const all = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK | windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK
	const want = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	if err := g.allowBreakaway(true); err != nil {
		t.Fatal(err)
	}
	if flags := limitFlags(t, g.job); flags&all != want {
		t.Errorf("the job's limits are %#x, want kill on close and breakaway for what asks alone", flags)
	}
	if err := g.start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if flags := limitFlags(t, g.job); flags&all != want || flags&windows.JOB_OBJECT_LIMIT_JOB_MEMORY == 0 {
		t.Errorf("once started the job's limits are %#x, want the memory limit beside kill on close and breakaway for what asks alone", flags)
	}
	if err := g.reap(); err != nil {
		t.Fatal(err)
	}
}

// TestBreakawayWithLimitsIsRefused: a run with Breakaway and a limit Windows holds is refused with
// errBreakawayLimits, which wraps ErrRefused, and Code -1, and its program is not started. One with
// PriorityLow, which is no limit, is not refused.
//
// What it costs when this fails: a caller that bounds a tree's memory or its count of processes gets
// a tree any process of which can step past the bound by asking.
func TestBreakawayWithLimitsIsRefused(t *testing.T) {
	t.Parallel()
	for name, lim := range map[string]Limits{"Processes": {Processes: 100}, "TreeMemory": {TreeMemory: treeLimit}} {
		mark := filepath.Join(t.TempDir(), "started")
		c := helperCmd(t, "touch", mark)
		c.Breakaway, c.Limits = true, lim
		res, err := Run(t.Context(), c)
		if !errors.Is(err, errBreakawayLimits) || !errors.Is(err, ErrRefused) || res.Code != -1 {
			t.Errorf("Breakaway with %s: %v, Code %d, want errBreakawayLimits, ErrRefused and Code -1", name, err, res.Code)
		}
		if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Breakaway with %s: the program's file: %v, want it not started", name, err)
		}
	}
	c := helperCmd(t, "write", "0", "0", "exit")
	c.Breakaway, c.Priority = true, PriorityLow
	if res, err := Run(t.Context(), c); err != nil || res.Code != 0 {
		t.Errorf("Breakaway with PriorityLow: %v, Code %d, want it run", err, res.Code)
	}
}

// TestAStartThatCannotLeaveEveryJobIsRefusedAndLeavesNoProcess: Start with Breakaway from a program
// of a run without Cmd.Breakaway is ErrNoBreakaway, says the caller's own job refused, and makes no
// process. From a program of a run with it, inside a run without, it is ErrNoBreakaway and says a
// job outside the caller's own refused: Windows lets the leader leave the inner job and keeps it in
// the outer in silence, and the leader and the process that was asked have both ended by the time
// the start returns. Where the process to ask cannot be made, whether the leader left is not known:
// the start fails with Windows' own refusal, not ErrNoBreakaway, and the leader has ended.
//
// What it costs when this fails: a caller that asked for a tree its run's end does not take gets one
// that ends with the run, and is told it left; or a refused start leaves a suspended process that no
// id names.
func TestAStartThatCannotLeaveEveryJobIsRefusedAndLeavesNoProcess(t *testing.T) {
	t.Parallel()
	for mode, want := range map[string]string{
		"asks":               "refused own\nstages -\nleft 0\n",
		"run-asks asks":      "refused outer\nstages guarded,asked\nleft 0\n",
		"run-asks asks-held": "refused unasked\nstages guarded\nleft 0\n",
	} {
		args := strings.Fields(mode)
		res, err := Run(t.Context(), helperCmd(t, args[0], args[1:]...))
		if err != nil || res.Code != 0 || string(res.Stdout) != want {
			t.Errorf("%s in a run with no Breakaway: %v, Code %d, stdout %q, stderr %q; want %q", mode, err, res.Code, res.Stdout, res.Stderr, want)
		}
	}
}

// TestATreeThatLeavesItsRunOutlivesIt: a program of a run with Breakaway, whose caller is in no job,
// starts a tree with Detached.Breakaway. The leader and the process it started still run once Run has
// returned, whether the program exited or the run was cut by its context, and Stop with the tree's
// id, from this process, ends both. A tree the program starts without Detached.Breakaway ends with
// the run, and so does a plain child, which did not ask to leave. A run at PriorityLow goes with
// Breakaway: the tree that leaves it is at the run's class, and one started with PriorityReset is at
// the ordinary one, with the process it started.
//
// What it costs when this fails: a worker's session host ends with the worker's own run, or its id
// no longer stops it, or it is held below normal for its whole life; or a run with Breakaway leaves
// processes behind that never asked to outlive it.
func TestATreeThatLeavesItsRunOutlivesIt(t *testing.T) {
	t.Parallel()
	if !outside(t) {
		return
	}
	own, err := ownPriority()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name      string
		leaves    bool
		cut       bool // the run ends by its context, not by its program's exit
		run, tree Priority
		class     int
	}{
		{"the program exits", true, false, PriorityNormal, PriorityNormal, own},
		{"the run is cut", true, true, PriorityNormal, PriorityNormal, own},
		{"the tree does not ask", false, true, PriorityNormal, PriorityNormal, own},
		{"the run is low", true, false, PriorityLow, PriorityNormal, lowPriority(own)},
		{"the run is low and the tree is reset", true, false, PriorityLow, PriorityReset, ordinaryPriority},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := watching(t)
			in, hold, err := pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _, _ = in.Close(), hold.Close() }() // hold is closed below where the program is to exit
			said, say := io.Pipe()
			cmd := helperCmd(t, "leave-by", strconv.FormatBool(c.leaves), strconv.Itoa(int(c.tree)), w.name)
			cmd.Breakaway, cmd.Priority, cmd.Stdin, cmd.Stdout, cmd.Stream = true, c.run, in, say, true
			ctx, cut := context.WithCancel(t.Context())
			defer cut()
			done := make(chan ran, 1)
			go func() {
				res, err := Run(ctx, cmd)
				_ = say.Close() // a PipeWriter's Close returns nil; it ends the read of a program that said too little
				done <- ran{res, err}
			}()
			got := lines(t, bufio.NewReader(said), 2)
			id := TreeID(got["id"])
			t.Cleanup(func() { _ = Stop(id) }) // one stopped below, or ended with the run, is stale
			tree := w.opened(t)
			child, err := strconv.Atoi(got["child"])
			if err != nil {
				t.Fatal(err)
			}
			stayed := []windows.Handle{heldProcess(t, child)}
			for i, h := range tree {
				if class, err := windows.GetPriorityClass(h); err != nil || int(class) != c.class {
					t.Errorf("process %d of the tree is at class %#x, %v, want %#x", i+1, class, err, c.class)
				}
			}
			if c.cut {
				cut()
			} else if err := hold.Close(); err != nil {
				t.Fatal(err)
			}
			r := <-done
			if c.cut && !endedWith(r.err, WhyCancelled) || !c.cut && (r.err != nil || r.res.Code != 0) {
				t.Fatalf("the run: %v, Code %d, stderr %q", r.err, r.res.Code, r.res.Stderr)
			}
			ended(t, "a child that did not ask to leave", stayed)
			if !c.leaves {
				ended(t, "a tree that did not ask to leave", tree)
				return
			}
			for i, h := range tree {
				if endsIn(t, h, 0) {
					t.Errorf("process %d of the tree ended with the run, want it running once Run has returned", i+1)
				}
			}
			if err := Stop(id); err != nil {
				t.Errorf("Stop of the tree that left: %v, want nil", err)
			}
			ended(t, "a tree that left, stopped by its id", tree)
		})
	}
}

// TestABreakawayStartByACallerInNoJobMakesNoSecondProcess: a caller in no job has nothing to leave,
// so Start with Breakaway goes through the steps of a start without it, and asks no second process.
//
// What it costs when this fails: a program no job holds pays for a process it has no use of at each
// start, or is refused a tree nothing would hold.
func TestABreakawayStartByACallerInNoJobMakesNoSecondProcess(t *testing.T) {
	t.Parallel()
	if !outside(t) {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, helperMode+"hold-while", strconv.Itoa(os.Getpid())) //nolint:gosec,noctx // the test binary itself, as a helper, stopped by its id
	cmd.Env = Bare()
	var stages []startStage
	tree, err := detachWith(cmd, Detached{Breakaway: true}, func(s startStage, _ int) { stages = append(stages, s) })
	if err != nil {
		t.Fatal(err)
	}
	if err := Stop(tree.ID); err != nil {
		t.Errorf("Stop: %v", err)
	}
	if _, err := tree.Leader.Wait(); err != nil {
		t.Errorf("the leader's wait: %v", err)
	}
	if want := []startStage{stageGuarded, stageGiven, stageResumed, stageFreed}; !slices.Equal(stages, want) {
		t.Errorf("the start's steps: %q, want %q", stages, want)
	}
}

// TestACallerKilledAsItsTreeLeavesLeavesNoProcess: a caller of Start with Breakaway, in a job that
// allows it, killed at any step before its tree is whole, leaves no process: the leader, which is in
// none of the caller's jobs by then, has ended within endsWithin with its guard, and the process that
// is asked whether the leader left, which is in no job at all, has ended by itself, as its stdin
// ended with the caller. A caller killed once the guard is lifted leaves the tree running.
//
// What it costs when this fails: a worker killed as it starts its session host leaves a process in
// no job, suspended or waiting, which nothing ends until the machine restarts.
func TestACallerKilledAsItsTreeLeavesLeavesNoProcess(t *testing.T) {
	t.Parallel()
	if !outside(t) {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Held open to the test's end, so its close is not what ends a process the caller left.
	job, err := killingJob("a job that allows breakaway")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(job) })
	if err := holdJob(job, Limits{}, true); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []startStage{stageGuarded, stageAsked, stageGiven, stageResumed, stageFreed} {
		t.Run(string(stage), func(t *testing.T) {
			t.Parallel()
			r, w, err := pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.Close() })
			caller := exec.Command(exe, helperMode+"detach-at", string(stage), strconv.Itoa(os.Getpid()), "breakaway") //nolint:gosec,noctx // the test binary itself, as a helper, which the test kills
			caller.Stdout, caller.Stderr = w, w
			err = startInJob(caller, job)
			_ = w.Close()
			if err != nil {
				t.Fatal(err)
			}
			br := bufio.NewReader(r)
			got := lines(t, br, 2)
			made := map[string]windows.Handle{}
			for _, word := range []string{"leader", "held"} { // at every stage but asked the two are one
				pid, err := strconv.Atoi(got[word])
				if err != nil {
					t.Fatalf("the %s pid: %v", word, err)
				}
				made[word] = heldProcess(t, pid)
			}
			if err := endTestProcess(caller); err != nil {
				t.Fatalf("killing the caller: %v", err)
			}
			_ = caller.Wait() // reaped; its exit is the kill's
			if stage == stageFreed {
				if out := lines(t, br, 1)["outlived"]; out != got["leader"] {
					t.Fatalf("the leader wrote that %q outlived its caller, want its own pid %s", out, got["leader"])
				}
				return
			}
			for word, h := range made {
				if !endsIn(t, h, endsWithin) {
					t.Errorf("the %s process %s still runs %v after its caller was killed at %s, want it ended", word, got[word], endsWithin, stage)
				}
			}
		})
	}
}
