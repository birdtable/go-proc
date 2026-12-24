//go:build windows

package proc

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the tests find, wait on and end the processes a killed caller left, by the calls Windows makes and reads them with
)

// heldProcess opens process pid to wait on it and end it: the handle names that process, and no
// later one with its pid, so a test that ends what is left ends nothing else. The test ends the
// process, if it still runs, and closes the handle at its own end.
func heldProcess(t *testing.T, pid int) windows.Handle {
	t.Helper()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatalf("opening process %d: %v", pid, err)
	}
	t.Cleanup(func() { endHeld(h) })
	return h
}

// endHeld ends the process h names, if it still runs, and closes h. A process that has ended
// refuses the end, which is what was wanted.
func endHeld(h windows.Handle) {
	_ = windows.TerminateProcess(h, 1) // one that has ended refuses it
	_ = windows.CloseHandle(h)         // a handle the test opened, closed once
}

// endsIn says whether the process h names ends within d.
func endsIn(t *testing.T, h windows.Handle, d time.Duration) bool {
	t.Helper()
	event, err := windows.WaitForSingleObject(h, uint32(d.Milliseconds()))
	switch {
	case err != nil:
		t.Fatalf("waiting for a process: %v", err)
	case event == windows.WAIT_OBJECT_0:
		return true
	case event != uint32(windows.WAIT_TIMEOUT):
		t.Fatalf("the wait for a process gave %#x", event)
	}
	return false
}

// TestACallerKilledBeforeItsTreeIsWholeLeavesNoLeader: a caller of Start killed at any step after
// its leader is in the guard job, the leader suspended in it, given its handle of the tree's job, or
// resumed in that job, takes the leader with it: the leader has ended within endsWithin. A caller
// killed once the guard is lifted leaves the tree running, as a detached tree outlives its caller:
// the leader writes that it outlived the caller. A caller killed in the guard after it starts a
// process by CreateProcess with every inheritable handle of its own takes the leader with it as well,
// and that process still runs: the guard's handle is the caller's alone, so no process the caller
// starts keeps the guard open.
//
// What it costs when this fails: a caller that dies as it starts a tree, killed by a test's timeout
// or by its user, leaves the leader suspended with no parent, in a job that does not end it when its
// handles close: a process no id names, which holds what it was given until the machine restarts;
// or, when the guard is not lifted, no detached tree outlives the process that started it; or a
// process any code of the caller's starts as the tree starts holds the guard, and the leader with it.
func TestACallerKilledBeforeItsTreeIsWholeLeavesNoLeader(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		stage      startStage
		outlives   bool
		inheritAll bool // the caller first starts a process with every inheritable handle of its own
	}{
		{stageGuarded, false, false},
		{stageGiven, false, false},
		{stageResumed, false, false},
		{stageFreed, true, false},
		{stageGuarded, false, true},
	} {
		name := string(c.stage)
		if c.inheritAll {
			name += " with every handle inherited"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// pipe, not os.Pipe, whose ends are inheritable here: a process another test starts
			// would take the write end, and the read would never end.
			r, w, err := pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.Close() })
			args := []string{helperMode + "detach-at", string(c.stage), strconv.Itoa(os.Getpid())}
			said := 1
			if c.inheritAll {
				args, said = append(args, "inherit-all"), 2
			}
			caller := exec.Command(exe, args...) //nolint:gosec,noctx // the test binary itself, as a helper, which the test kills
			caller.Stdout, caller.Stderr = w, w
			err = startTestProcess(caller)
			_ = w.Close()
			if err != nil {
				t.Fatal(err)
			}
			br := bufio.NewReader(r)
			got := lines(t, br, said)
			pid, err := strconv.Atoi(got["held"])
			if err != nil {
				t.Fatalf("the caller's leader pid: %v", err)
			}
			leader := heldProcess(t, pid)
			var holder windows.Handle
			if c.inheritAll {
				h, err := strconv.Atoi(got["inheriting"])
				if err != nil {
					t.Fatalf("the pid of the process that inherits the caller's handles: %v", err)
				}
				holder = heldProcess(t, h)
			}
			if err := endTestProcess(caller); err != nil {
				t.Fatalf("killing the caller: %v", err)
			}
			_ = caller.Wait() // reaped; its exit is the kill's
			if c.outlives {
				if got := lines(t, br, 1)["outlived"]; got != strconv.Itoa(pid) {
					t.Fatalf("the leader wrote that %q outlived its caller, want its own pid %d", got, pid)
				}
				return
			}
			if !endsIn(t, leader, endsWithin) {
				t.Fatalf("the leader %d still runs %v after its caller was killed at %s, want it ended with the guard job", pid, endsWithin, name)
			}
			if c.inheritAll && endsIn(t, holder, 0) {
				t.Fatal("the process that inherits the caller's handles has ended, so the row shows nothing of what it holds")
			}
		})
	}
}

// raceRuns is how many callers TestACallerKilledAsItStartsLeavesNoProcessOnceItIsInItsJob kills for
// each of Start and Run, and raceStep how much later than the one before each kill comes after the
// caller says it is about to start: the kills land from 0 to raceRuns-1 steps after the go.
const (
	raceRuns = 100
	raceStep = 100 * time.Microsecond
)

// raceOutcome is what one killed caller wrote after its go, and what it left.
type raceOutcome struct {
	pid     int           // the leader it wrote was guarded, or 0
	guarded time.Duration // from its go to that leader in the guard, or 0
	resumed bool          // it wrote that the leader was resumed
	refused string        // the error of a start refused with "Access is denied" once the kill had begun, or empty
	left    []string      // each process it made that still ran after the kill, and should not have
}

// TestACallerKilledAsItStartsLeavesNoProcess: a caller of Start, or of Run, killed as close after
// the start as the test can, at a delay that grows over raceRuns runs, leaves no process: Windows
// makes the process in its guard job (Start) or its job (Run) before its first instruction (born),
// so there is no window in which a kill leaves it suspended in no job. A leader its caller wrote was
// guarded, and not yet resumed, has ended within endsWithin, and any other process the caller made
// within orphanGrace. One resumed may outlive the kill, as its guard may be lifted, and is not
// judged. A caller may also write that its start was refused with "Access is denied", if the
// refusal came back once the kill had begun: a start in a process that is being ended. One that came
// back before the kill has a cause of its own, and fails the test, as does one after the leader was
// resumed. What a caller left is looked for whatever it wrote, and a leader in its guard is judged
// though its start was refused after. The time from the go to the guard, and each such refusal, are
// reported.
//
// What it costs when this fails: a caller killed as it starts leaves a process suspended with no
// parent and no job to end it, which proc's Windows docs say it does not.
func TestACallerKilledAsItStartsLeavesNoProcess(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"start", "run"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			var guarded []time.Duration
			refused := 0
			for i := range raceRuns {
				delay := time.Duration(i) * raceStep
				o, err := raceOnce(t, kind, delay)
				if err != nil {
					t.Errorf("%s, killed %v after the go: %v", kind, delay, err)
				}
				for _, l := range o.left {
					t.Errorf("%s, killed %v after the go: %s", kind, delay, l)
				}
				if err != nil {
					return // what it wrote is no kill's doing, and the next callers would say the same
				}
				if o.guarded > 0 {
					guarded = append(guarded, o.guarded)
				}
				if o.refused != "" {
					refused++
					t.Logf("%s, killed %v after the go: its start was refused as it was ended: %s", kind, delay, o.refused)
				}
			}
			t.Logf("%s: %d callers killed 0 to %v after the go; go to guard %s; %d refused as they were ended",
				kind, raceRuns, (raceRuns-1)*raceStep, spread(guarded), refused)
		})
	}
}

// TestACallerThatSaysItsStartWasRefusedIsStillLookedAt: raceOnce names the process a caller left
// that wrote its start was refused as it was ended, so the refusal excuses the line alone.
//
// What it costs when this fails: a start that is refused and yet leaves a process passes
// TestACallerKilledAsItStartsLeavesNoProcess.
func TestACallerThatSaysItsStartWasRefusedIsStillLookedAt(t *testing.T) {
	t.Parallel()
	o, err := raceOnce(t, "left", 0)
	if err != nil {
		t.Fatal(err)
	}
	if o.refused == "" || len(o.left) != 1 {
		t.Errorf("a caller that wrote a refusal and left one process: refused %q, left %q, want the refusal and that process", o.refused, o.left)
	}
}

// TestWhatAKilledCallerMayHaveWritten: raceSaid takes what a caller killed at 100 may have written
// after its go: nothing, a guarded line, that and a resumed line, or a refused line of a time from
// 100 on, alone or after a guarded line. It gives an error for a refusal before the kill, for one
// after a resumed line, for a second one, for one with no time or no quoted error, and for every other
// line, another error of the helper's among them.
//
// What it costs when this fails: a start Windows refuses for a reason of its own passes as the
// kill's doing, or a kill that lands in a start fails a run of CI that has no fault.
func TestWhatAKilledCallerMayHaveWritten(t *testing.T) {
	t.Parallel()
	const killed = 100
	for _, c := range []struct {
		rest string
		want raceOutcome
		ok   bool
	}{
		{"", raceOutcome{}, true},
		{"guarded 7 2ms\n", raceOutcome{pid: 7, guarded: 2 * time.Millisecond}, true},
		{"guarded 7 2ms\nresumed\n", raceOutcome{pid: 7, guarded: 2 * time.Millisecond, resumed: true}, true},
		{"refused 100 \"the error\"\n", raceOutcome{refused: "the error"}, true},
		{"refused 101 \"the error\\nand another\"\n", raceOutcome{refused: "the error\nand another"}, true},
		{"guarded 7 2ms\nrefused 101 \"the error\"\n", raceOutcome{pid: 7, guarded: 2 * time.Millisecond, refused: "the error"}, true},
		{"refused 99 \"the error\"\n", raceOutcome{}, false},
		{"guarded 7 2ms\nrefused 99 \"the error\"\n", raceOutcome{}, false},
		{"refused \"the error\"\n", raceOutcome{}, false},
		{"refused 101\n", raceOutcome{}, false},
		{"refused 101 the error\n", raceOutcome{}, false},
		{"refused 101 \"the error\"\nand another\n", raceOutcome{}, false},
		{"refused 101 \"the error\"\nrefused 102 \"the error\"\n", raceOutcome{}, false},
		{"refused 101 \"the error\"\nguarded 7 2ms\n", raceOutcome{}, false},
		{"guarded 7 2ms\nrefused 101 \"the error\"\nresumed\n", raceOutcome{}, false},
		{"guarded 7 2ms\nresumed\nrefused 101 \"the error\"\n", raceOutcome{}, false},
		{"resumed\n", raceOutcome{}, false},
		{"proc helper: proc: the run is refused and its program was not started: another error\n", raceOutcome{}, false},
	} {
		got, err := raceSaid(c.rest, killed)
		if (err == nil) != c.ok {
			t.Errorf("raceSaid(%q) gave the error %v, want one: %v", c.rest, err, !c.ok)
		}
		if c.ok && (got.pid != c.want.pid || got.guarded != c.want.guarded || got.resumed != c.want.resumed || got.refused != c.want.refused) {
			t.Errorf("raceSaid(%q) = %+v, want %+v", c.rest, got, c.want)
		}
	}
}

// raceSaid reads rest, what a race helper wrote after its go, whose kill began at killed (preciseNow):
// what it holds up to a line that no killed caller writes, and an error naming that line.
func raceSaid(rest string, killed int64) (raceOutcome, error) {
	var o raceOutcome
	for line := range strings.Lines(rest) {
		word, values, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		first, second, _ := strings.Cut(values, " ")
		switch {
		case word == "guarded" && o.pid == 0 && o.refused == "":
			o.pid, _ = strconv.Atoi(first)
			o.guarded, _ = time.ParseDuration(second)
		case word == "resumed" && o.pid != 0 && !o.resumed && o.refused == "":
			o.resumed = true
		case word == "refused" && !o.resumed && o.refused == "":
			at, noTime := strconv.ParseInt(first, 10, 64)
			why, noError := strconv.Unquote(second)
			if err := errors.Join(noTime, noError); err != nil {
				return o, fmt.Errorf("the race helper wrote %q after go, a refusal with no time or no quoted error: %w", rest, err)
			}
			if at < killed {
				return o, fmt.Errorf("the start was refused %v before the kill, for a reason of its own: %s", time.Duration(killed-at), why)
			}
			o.refused = why
		default:
			return o, fmt.Errorf("the race helper wrote %q after go, want a guarded line, then a resumed or a refused line, or less, or a refused line alone", rest)
		}
	}
	return o, nil
}

// spread says the least, the median and the most of ds, and how many there are.
func spread(ds []time.Duration) string {
	if len(ds) == 0 {
		return "not written"
	}
	slices.Sort(ds)
	return fmt.Sprintf("least %v, median %v, most %v, of %d", ds[0], ds[len(ds)/2], ds[len(ds)-1], len(ds))
}

// raceOnce starts a race helper of kind, kills it delay after it says go, and gives what it wrote and
// what the kill left. A leader the helper wrote was guarded, and not resumed, is left if it still runs
// endsWithin after the kill; one it wrote was resumed is not judged. Any other process the helper made
// that still runs orphanGrace after the kill was left in no job. Each is ended at the test's end. An
// error is raceSaid's, and what was left is given with it.
func raceOnce(t *testing.T, kind string, delay time.Duration) (raceOutcome, error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	caller := exec.Command(exe, helperMode+"race", kind, strconv.Itoa(os.Getpid())) //nolint:gosec,noctx // the test binary itself, as a helper, which the test kills
	caller.Stdout, caller.Stderr = w, w
	err = startTestProcess(caller)
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(r)
	if line, err := br.ReadString('\n'); err != nil || line != "go\n" {
		t.Fatalf("the race helper wrote %q (%v), want go", line, err)
	}
	for begun := time.Now(); time.Since(begun) < delay; {
		runtime.Gosched() // a wait finer than a timer's, which lands each kill raceStep later than the one before
	}
	killed := preciseNow() // just before the kill, so a refusal the kill brought about is never read as earlier
	if err := endTestProcess(caller); err != nil {
		t.Fatalf("killing the caller: %v", err)
	}
	born, ended := lifeOf(t, caller)
	_ = caller.Wait() // reaped; its exit is the kill's
	rest, err := io.ReadAll(br)
	if err != nil {
		t.Fatalf("reading what the race helper wrote: %v", err)
	}
	o, said := raceSaid(string(rest), killed)
	for pid, h := range childrenOf(t, caller.Process.Pid, born, ended, filepath.Base(exe)) {
		switch {
		case pid == o.pid && o.resumed:
			// may outlive the kill once the guard is lifted, as a detached tree does; ended at the test's end
		case pid == o.pid:
			if !endsIn(t, h, endsWithin) {
				o.left = append(o.left, fmt.Sprintf("the process %d its caller had put in its guard still runs %v after the caller was killed, want it ended", pid, endsWithin))
			}
		case !endsIn(t, h, orphanGrace):
			o.left = append(o.left, fmt.Sprintf("the process %d its caller made still runs %v after the caller was killed, want it ended with its job", pid, orphanGrace))
		}
	}
	return o, said
}

// orphanGrace is how long after its caller's end a process the caller made, and wrote no guard for,
// has to end before raceOnce counts it as left. One in its job is ended by the job as the caller's
// handles close, before the caller's own end, so it ends within milliseconds; one left in no job
// never ends, and a wait of endsWithin for each would cost the run minutes.
const orphanGrace = 2 * time.Second

// lifeOf waits for the killed process c to end and gives when it was made and when it ended.
func lifeOf(t *testing.T, c *process) (born, ended windows.Filetime) {
	t.Helper()
	var creation, exit, kernel, user windows.Filetime
	var timed error
	err := c.Process.WithHandle(func(h uintptr) {
		if _, timed = windows.WaitForSingleObject(windows.Handle(h), windows.INFINITE); timed == nil {
			timed = windows.GetProcessTimes(windows.Handle(h), &creation, &exit, &kernel, &user)
		}
	})
	if err = errors.Join(err, timed); err != nil {
		t.Fatalf("reading when the caller ended: %v", err)
	}
	return creation, exit
}

// childrenOf gives a handle of each process whose parent pid is parent, made from born, parent's
// making, to ended, its end, and whose program file is named image, by its pid: the processes parent
// made, and not those of an earlier or a later process that had its pid, as an earlier caller whose
// orphan still waits for the test's end may have. Each is ended, if it still runs, and closed at the
// test's end.
func childrenOf(t *testing.T, parent int, born, ended windows.Filetime, image string) map[int]windows.Handle {
	t.Helper()
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Fatalf("listing the processes: %v", err)
	}
	defer func() { _ = windows.CloseHandle(snap) }()
	children := map[int]windows.Handle{}
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	for err = windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		if int(pe.ParentProcessID) != parent || !strings.EqualFold(windows.UTF16ToString(pe.ExeFile[:]), image) {
			continue
		}
		h, opened := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pe.ProcessID)
		if opened != nil {
			continue // gone since the list was taken
		}
		var creation, exit, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil || creation.Nanoseconds() < born.Nanoseconds() || creation.Nanoseconds() > ended.Nanoseconds() {
			_ = windows.CloseHandle(h) // not parent's: made before it or after it ended, or not read
			continue
		}
		t.Cleanup(func() { endHeld(h) })
		children[int(pe.ProcessID)] = h
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		t.Fatalf("listing the processes: %v", err)
	}
	return children
}
