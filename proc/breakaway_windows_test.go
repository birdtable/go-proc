//go:build windows

package proc

import (
	"bufio"
	"context"
	"errors"
	"io"
	"maps"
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

// TestABreakawayRunsJobLetsGoOnlyWhatAsks: the job of a run with AllowBreakaway is set to kill its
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

// TestBreakawayWithLimitsIsRefused: a run with AllowBreakaway and a limit Windows holds is refused with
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
		c.AllowBreakaway, c.Limits = true, lim
		res, err := Run(t.Context(), c)
		if !errors.Is(err, errBreakawayLimits) || !errors.Is(err, ErrRefused) || res.Code != -1 {
			t.Errorf("AllowBreakaway with %s: %v, Code %d, want errBreakawayLimits, ErrRefused and Code -1", name, err, res.Code)
		}
		if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("AllowBreakaway with %s: the program's file: %v, want it not started", name, err)
		}
	}
	c := helperCmd(t, "write", "0", "0", "exit")
	c.AllowBreakaway, c.Priority = true, PriorityLow
	if res, err := Run(t.Context(), c); err != nil || res.Code != 0 {
		t.Errorf("AllowBreakaway with PriorityLow: %v, Code %d, want it run", err, res.Code)
	}
}

// TestAStartThatCannotLeaveEveryJobIsRefusedAndLeavesNoProcess: Start with Breakaway from a program
// of a run without Cmd.AllowBreakaway is ErrNoBreakaway, says the caller's own job refused, and makes no
// process. From a program of a run with it, inside a run without, it is ErrNoBreakaway and says a
// job outside the caller's own refused: Windows lets the leader leave the inner job and keeps it in
// the outer in silence, and the leader and the process that was asked have both ended by the time
// the start returns. Where the process to ask cannot be made, whether the leader left is not known:
// the start fails with Windows' own refusal, not ErrNoBreakaway, and the leader has ended. So it is
// where that process is made and Windows refuses to say whether a job holds it, and both have ended.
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
		"run-asks asks-dark": "refused unasked\nstages guarded,asked\nleft 0\n",
	} {
		args := strings.Fields(mode)
		res, err := Run(t.Context(), helperCmd(t, args[0], args[1:]...))
		if err != nil || res.Code != 0 || string(res.Stdout) != want {
			t.Errorf("%s in a run with no AllowBreakaway: %v, Code %d, stdout %q, stderr %q; want %q", mode, err, res.Code, res.Stdout, res.Stderr, want)
		}
	}
}

// TestATreeThatLeavesItsRunOutlivesIt: a program of a run with AllowBreakaway, whose caller is in no job,
// starts a tree with Detached.Breakaway. The leader and the process it started still run once Run has
// returned, whether the program exited or the run was cut by its context, and Stop with the tree's
// id, from this process, ends both. A tree the program starts without Detached.Breakaway ends with
// the run, and so does a plain child, which did not ask to leave. A run at PriorityLow goes with
// AllowBreakaway: the tree that leaves it is at the run's class, and one started with PriorityReset is at
// the ordinary one, with the process it started.
//
// What it costs when this fails: a worker's session host ends with the worker's own run, or its id
// no longer stops it, or it is held below normal for its whole life; or a run with AllowBreakaway leaves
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
			cmd.AllowBreakaway, cmd.Priority, cmd.Stdin, cmd.Stdout, cmd.Stream = true, c.run, in, say, true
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
	job, err := killingJob("a job that allows breakaway", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(job) })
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

// leads starts the leads helper of mode and args detached, as d says, from this process, and gives the
// tree and a reader of what its leader writes. The tree is stopped and its leader reaped when the test
// ends. at is detachWith's; nil goes by Start itself. The reader is given to at too, which is called
// before leads returns.
func leads(t *testing.T, d Detached, at func(startStage, *bufio.Reader), mode string, args ...string) (Tree, *bufio.Reader) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	defer w.Close()
	said := bufio.NewReader(r)
	d.Path, d.Args, d.Env, d.Output = exe, slices.Concat([]string{helperMode + "leads", strconv.Itoa(os.Getpid()), mode}, args), Bare("GORACE"), w
	var tree Tree
	if at == nil {
		tree, err = Start(d)
	} else {
		cmd := exec.Command(d.Path, d.Args...) //nolint:gosec,noctx // the test binary itself, as a helper, stopped by its id
		cmd.Env, cmd.Stdout, cmd.Stderr = d.Env, d.Output, d.Output
		tree, err = detachWith(cmd, d, func(s startStage, _ int) {
			if s == stageResumed {
				_ = w.Close() // the leader has its own, so at's read ends where the leader does; the deferred close is then a second
			}
			at(s, said)
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = Stop(tree.ID) // one the test stopped is stale
		_, _ = tree.Leader.Wait()
	})
	return tree, said
}

// TestATreeThatAllowsBreakawayLetsGoOnlyWhatAsks: a caller in no job starts a first tree with
// Breakaway and AllowBreakaway. A second tree, started with Breakaway by a program of a run with
// AllowBreakaway that the first one's leader makes, is running once that run has ended and once the
// first tree is stopped, and its own Stop ends it. So is one the leader starts itself, and one it
// starts while its own start is held before the guard is lifted. A second tree that did not ask, and
// a plain child, are ended by the first tree's Stop.
//
// What it costs when this fails: a session host started by a worker of a detached engine is refused,
// at every start or by chance at the first, or ends with the engine; or Stop of a tree that allows
// leaving misses processes that never asked to.
func TestATreeThatAllowsBreakawayLetsGoOnlyWhatAsks(t *testing.T) {
	t.Parallel()
	if !outside(t) {
		return
	}
	for _, c := range []struct {
		name   string
		by     []string // the mode the leader runs, before leave-by's own arguments
		leaves bool
		early  bool // the second tree starts while the first one's guard is not lifted
	}{
		{"a program of its leader's run asks", []string{"run-asks", "leave-by"}, true, false},
		{"its leader asks", []string{"leave-by"}, true, false},
		{"its leader asks before the guard is lifted", []string{"leave-by"}, true, true},
		{"its leader does not ask", []string{"leave-by"}, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := watching(t)
			var got map[string]string
			var at func(startStage, *bufio.Reader)
			if c.early {
				at = func(s startStage, said *bufio.Reader) {
					if s == stageResumed {
						got = lines(t, said, 3)
					}
				}
			}
			args := slices.Concat(c.by[1:], []string{strconv.FormatBool(c.leaves), strconv.Itoa(int(PriorityNormal)), w.name})
			first, said := leads(t, Detached{Breakaway: true, AllowBreakaway: true}, at, c.by[0], args...)
			if !c.early {
				got = lines(t, said, 3)
			}
			if got["done"] != "0 true" {
				t.Fatalf("the leader's helper gave %q, want 0 and a mode", got["done"])
			}
			second := TreeID(got["id"])
			t.Cleanup(func() { _ = Stop(second) }) // one stopped below, or ended with the first, is stale
			tree := w.opened(t)
			var child []windows.Handle
			if len(c.by) == 1 { // a run's own child ended with the run
				pid, err := strconv.Atoi(got["child"])
				if err != nil {
					t.Fatal(err)
				}
				child = append(child, heldProcess(t, pid))
			}
			if err := Stop(first.ID); err != nil {
				t.Fatalf("Stop of the first tree: %v", err)
			}
			if _, err := first.Leader.Wait(); err != nil {
				t.Fatalf("the first leader's wait: %v", err)
			}
			for _, h := range child {
				if !endsIn(t, h, endsWithin) {
					t.Errorf("a child that did not ask to leave still runs %v after the first tree's Stop, want it ended", endsWithin)
				}
			}
			if !c.leaves {
				for i, h := range tree {
					if !endsIn(t, h, endsWithin) {
						t.Errorf("process %d of a tree that did not ask to leave still runs %v after the first tree's Stop, want it ended", i+1, endsWithin)
					}
				}
				return
			}
			for i, h := range tree {
				if endsIn(t, h, 0) {
					t.Errorf("process %d of the second tree ended with the first, want it running", i+1)
				}
			}
			if err := Stop(second); err != nil {
				t.Errorf("Stop of the second tree: %v, want nil", err)
			}
			ended(t, "the second tree, stopped by its id", tree)
		})
	}
}

// TestEndTreeIDEndsWhatLeftOnlyWhileItsParentRuns: a second tree that left a first one with Breakaway is
// ended by EndTreeID of the first while the process that started it runs, here the first one's leader.
// Where that process has exited, here a program of a run of the leader's, nothing leads from the first
// tree to the second: it runs on, and its own Stop ends it.
//
// What it costs when this fails: the docs of AllowBreakaway name the wrong processes, so a caller that
// ends a tree by EndTreeID leaves one it counted on ending, or ends a session host that was to stay.
func TestEndTreeIDEndsWhatLeftOnlyWhileItsParentRuns(t *testing.T) {
	t.Parallel()
	if !outside(t) {
		return
	}
	for _, c := range []struct {
		name string
		by   []string // the mode the leader runs, before leave-by's own arguments
		ends bool
	}{
		{"its parent runs", []string{"leave-by"}, true},
		{"its parent has exited", []string{"run-asks", "leave-by"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := watching(t)
			args := slices.Concat(c.by[1:], []string{"true", strconv.Itoa(int(PriorityNormal)), w.name})
			first, said := leads(t, Detached{Breakaway: true, AllowBreakaway: true}, nil, c.by[0], args...)
			got := lines(t, said, 3)
			if got["done"] != "0 true" {
				t.Fatalf("the leader's helper gave %q, want 0 and a mode", got["done"])
			}
			second := TreeID(got["id"])
			t.Cleanup(func() { _ = Stop(second) }) // one that has ended is stale
			tree := w.opened(t)
			end, err := EndTreeID(first.ID, 0)
			if err != nil {
				t.Fatalf("EndTreeID of the first tree = %+v, %v, want nil", end, err)
			}
			if c.ends {
				for i, h := range tree {
					if !endsIn(t, h, endsWithin) {
						t.Errorf("process %d of the second tree still runs %v after EndTreeID of the first, want it ended, as its parent ran", i+1, endsWithin)
					}
				}
				return
			}
			for i, h := range tree {
				pid, err := windows.GetProcessId(h)
				if err != nil {
					t.Fatalf("the pid of process %d of the second tree: %v", i+1, err)
				}
				// What it ended is asked too: a process just ended may not have exited yet, so it reads as running.
				if _, took := signalledHas(end, int(pid)); took || endsIn(t, h, 0) {
					t.Errorf("process %d of the second tree, pid %d, ended with EndTreeID of the first, which ended %v, want it running, as its parent had exited", i+1, pid, end.Signalled)
				}
			}
			if err := Stop(second); err != nil {
				t.Errorf("Stop of the second tree: %v, want nil", err)
			}
			ended(t, "the second tree, stopped by its id", tree)
		})
	}
}

// TestATreeThatDoesNotAllowBreakawayLetsNothingLeave: in a first tree started with Breakaway alone, by
// a caller in no job, a Start with Breakaway is ErrNoBreakaway and leaves no process: by its leader,
// where the error names the caller's own job and no process is made, and by a program of a run with
// AllowBreakaway its leader makes, where it names a job outside that one.
//
// What it costs when this fails: a caller that did not ask for it gets a tree that Stop does not end
// the whole of.
func TestATreeThatDoesNotAllowBreakawayLetsNothingLeave(t *testing.T) {
	t.Parallel()
	if !outside(t) {
		return
	}
	for mode, want := range map[string]map[string]string{
		"asks":          {"refused": "own", "stages": "-", "left": "0", "done": "0 true"},
		"run-asks asks": {"refused": "outer", "stages": "guarded,asked", "left": "0", "done": "0 true"},
	} {
		t.Run(mode, func(t *testing.T) { // its own test, as lines ends one that has failed
			t.Parallel()
			args := strings.Fields(mode)
			_, said := leads(t, Detached{Breakaway: true}, nil, args[0], args[1:]...)
			if got := lines(t, said, 4); !maps.Equal(got, want) {
				t.Errorf("%s in a tree with no AllowBreakaway: %q, want %q", mode, got, want)
			}
		})
	}
}

// foreCaller is a fore-asks helper: a process of a run with AllowBreakaway that calls Foreground and does
// what the test tells it.
type foreCaller struct {
	said *bufio.Reader
	hold *os.File
	over chan struct{} // closed once the helper's run has returned r
	r    ran
}

// foreAsked starts the fore-asks helper with allows, early and the program's mode and arguments. The
// helper is let go, and what it wrote to stderr logged where the test has failed, when the test ends.
func foreAsked(t *testing.T, allows, early bool, program ...string) *foreCaller {
	t.Helper()
	in, hold, err := pipe()
	if err != nil {
		t.Fatal(err)
	}
	said, say := io.Pipe()
	cmd := helperCmd(t, "fore-asks", slices.Concat([]string{strconv.FormatBool(allows), strconv.FormatBool(early)}, program)...)
	cmd.AllowBreakaway, cmd.Stdin, cmd.Stdout, cmd.Stream = true, in, say, true
	c := &foreCaller{said: bufio.NewReader(said), hold: hold, over: make(chan struct{})}
	go func() {
		defer close(c.over)
		c.r.res, c.r.err = Run(t.Context(), cmd)
		_ = say.Close() // a PipeWriter's Close returns nil; it ends the read of a helper that said too little
	}()
	t.Cleanup(func() {
		_, _, _ = said.Close(), hold.Close(), in.Close() // hold is closed already where the test came to leave
		<-c.over
		if t.Failed() {
			t.Logf("the caller of Foreground: %v, Code %d, stderr %q", c.r.err, c.r.res.Code, c.r.res.Stderr)
		}
	})
	return c
}

// tell has the helper do step, one of fore-asks's.
func (c *foreCaller) tell(t *testing.T, step string) {
	t.Helper()
	if _, err := c.hold.WriteString(step + "\n"); err != nil {
		t.Fatal(err)
	}
}

// result waits for Foreground to return, and fails the test where the run ended otherwise than by want.
func (c *foreCaller) result(t *testing.T, want string) {
	t.Helper()
	if got := lines(t, c.said, 1); got["result"] != want {
		t.Fatalf("Foreground's caller wrote %q, want its run ended by %q", got, want)
	}
}

// leave lets the helper exit, and waits until it and the run it is in have ended.
func (c *foreCaller) leave(t *testing.T) {
	t.Helper()
	if err := c.hold.Close(); err != nil {
		t.Fatal(err)
	}
	<-c.over
	if c.r.err != nil || c.r.res.Code != 0 {
		t.Fatalf("the caller of Foreground: %v, Code %d", c.r.err, c.r.res.Code)
	}
}

// TestWhatLeftAForegroundRunOutlivesIt: a program of a Foreground run with AllowBreakaway, whose caller is
// in no job that forbids it, starts a tree with Detached.Breakaway. Where the process that started it has
// exited, the program itself or a program of a run of the program's, the tree still runs once Foreground
// has returned, by the program's exit or the context's end, once the context has ended and once the
// process that called Foreground has exited, and Stop with its id ends it. So it is where the tree starts
// before the guard is lifted. Where the process that started it still runs in the Foreground's tree as
// the context ends, the tree ends with the run, as the docs of the field say.
//
// What it costs when this fails: a session host that a short client starts under a program run in the
// foreground is refused, at every start or by chance at the first, or ends with that program; or the docs
// name the wrong processes as those that stay.
func TestWhatLeftAForegroundRunOutlivesIt(t *testing.T) {
	t.Parallel()
	if !outside(t) {
		return
	}
	client := []string{"leads", strconv.Itoa(os.Getpid()), "run-asks", "leave-by"} // the program holds, and what started the tree has exited
	for _, c := range []struct {
		name       string
		early, cut bool
		by         []string // the program's mode, before leave-by's own arguments
		ends       bool
	}{
		{"its parent is the program, which exits", false, false, []string{"leave-by"}, false},
		{"its parent has exited as the context ends", false, true, client, false},
		{"it starts before the guard is lifted", true, true, client, false},
		{"its parent runs as the context ends", false, true, []string{"leave-by"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := watching(t)
			caller := foreAsked(t, true, c.early, slices.Concat(c.by, []string{"true", strconv.Itoa(int(PriorityNormal)), w.name})...)
			got := lines(t, caller.said, 1) // alone, as a program that is refused says "done" and no more
			if got["id"] == "" {
				t.Fatalf("the program wrote %q, want the id of the tree it started", got)
			}
			id := TreeID(got["id"])
			t.Cleanup(func() { _ = Stop(id) }) // one that has ended is stale
			more := 1
			if len(c.by) > 1 {
				more = 2 // leads writes "done" after the plain child's line
			}
			_ = lines(t, caller.said, more)
			tree := w.opened(t)
			if c.early {
				caller.tell(t, "free")
			}
			if c.cut {
				caller.tell(t, "cut")
				caller.result(t, "none")
			} else {
				caller.tell(t, "end")
				caller.result(t, string(EndExited))
			}
			if c.ends {
				for i, h := range tree {
					if !endsIn(t, h, endsWithin) {
						t.Errorf("process %d of the tree that left still runs %v after Foreground returned, want it ended, as its parent ran", i+1, endsWithin)
					}
				}
				return
			}
			caller.leave(t)
			for i, h := range tree {
				if endsIn(t, h, 0) {
					t.Errorf("process %d of the tree that left ended with the Foreground run, want it running", i+1)
				}
			}
			if err := Stop(id); err != nil {
				t.Errorf("Stop of the tree that left: %v, want nil", err)
			}
			ended(t, "the tree that left, stopped by its id", tree)
		})
	}
}

// TestAForegroundThatAllowsBreakawayEndsWhatDidNotAsk: a program of a Foreground run with AllowBreakaway
// starts a plain child, which starts one of its own. Both have ended once Foreground has returned, while the
// process that called it still runs, though another tree left the run; and so has a tree the program
// started without Detached.Breakaway, where the context ended the run.
//
// What it costs when this fails: a run that lets one session host go leaves behind every process its
// program ever started, and nobody ends them.
func TestAForegroundThatAllowsBreakawayEndsWhatDidNotAsk(t *testing.T) {
	t.Parallel()
	if !outside(t) {
		return
	}
	for name, leaves := range map[string]bool{"another tree left and the program exits": true, "nothing asked and the context ends": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, beside := watching(t), watchingAs(t, "-beside")
			caller := foreAsked(t, true, false, "beside", beside.name, "leave-by", strconv.FormatBool(leaves), strconv.Itoa(int(PriorityNormal)), w.name)
			id := TreeID(lines(t, caller.said, 2)["id"])
			t.Cleanup(func() { _ = Stop(id) }) // one that has ended is stale
			tree, stayed := w.opened(t), beside.opened(t)
			if leaves {
				caller.tell(t, "end")
				caller.result(t, string(EndExited))
			} else {
				caller.tell(t, "cut")
				caller.result(t, "none")
				stayed = append(stayed, tree...)
			}
			for i, h := range stayed {
				if !endsIn(t, h, endsWithin) {
					t.Errorf("process %d of %d that did not ask to leave still runs %v after Foreground returned, want it ended", i+1, len(stayed), endsWithin)
				}
			}
			if leaves && endsIn(t, tree[0], 0) {
				t.Error("the tree that left ended with the Foreground run, want it running")
			}
		})
	}
}

// TestAForegroundThatDoesNotAllowBreakawayLetsNothingLeave: in a Foreground run without AllowBreakaway, whose
// caller is in no job that forbids it, a Start with Breakaway is ErrNoBreakaway and leaves no process: by
// the program, where the error names the caller's own job and no process is made, and by a program of a
// run with AllowBreakaway the program makes, where it names a job outside that one.
//
// What it costs when this fails: a caller that did not ask for it runs a program whose processes outlive
// the run, and is told nothing.
func TestAForegroundThatDoesNotAllowBreakawayLetsNothingLeave(t *testing.T) {
	t.Parallel()
	if !outside(t) {
		return
	}
	for mode, want := range map[string]map[string]string{
		"asks":          {"refused": "own", "stages": "-", "left": "0", "result": string(EndExited)},
		"run-asks asks": {"refused": "outer", "stages": "guarded,asked", "left": "0", "result": string(EndExited)},
	} {
		t.Run(mode, func(t *testing.T) { // its own test, as lines ends one that has failed
			t.Parallel()
			caller := foreAsked(t, false, false, strings.Fields(mode)...)
			if got := lines(t, caller.said, 4); !maps.Equal(got, want) {
				t.Errorf("%s in a Foreground run with no AllowBreakaway: %q, want %q", mode, got, want)
			}
			caller.leave(t)
		})
	}
}
