package proc

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a row reads whether a process has ended by a handle it opened, which the calls of x/sys alone open
)

// endedAfter is a planted "has it ended": no for the first of its reads, then yes. reads is how many
// were made.
type endedAfter struct{ no, reads int }

// ended is the answer, as runsOn asks for it.
func (e *endedAfter) ended(windows.Handle) bool {
	e.reads++
	return e.reads > e.no
}

// never is a planted "has it ended" of a process that never does.
func never(windows.Handle) bool { return false }

// alwaysOne is a planted count of a job that never empties.
func alwaysOne() (int, error) { return 1, nil }

// TestAProcessWhoseExitCodeIsSetRunsOnUntilItHasEnded: a process this test ended, whose exit code is
// set, runs on for runsOn while "has it ended" is planted to say no, and not once its handle is read.
// With another creation time it is another process, and does not run on.
//
// What it costs when this fails: EndTree and EndTreeID on Windows return, Alive empty, while a process
// they ended still holds its files.
func TestAProcessWhoseExitCodeIsSetRunsOnUntilItHasEnded(t *testing.T) {
	t.Parallel()
	_, job, p := heldJob(t)
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(p.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := windows.TerminateJobObject(job, 1); err != nil {
		t.Fatal(err)
	}
	ended(t, "the process of the job this test ended", []windows.Handle{h})
	_, live, err := createdAt(p.Pid)
	if err != nil || live {
		t.Fatalf("the ended process %d reads live %v, %v, want its exit code set", p.Pid, live, err)
	}
	if !runsOn(p.Pid, p.Born, never) || runsOn(p.Pid, p.Born, hasEnded) || runsOn(p.Pid, p.Born+1, never) {
		t.Errorf("process %d runs on: %v while it is said not to have ended, %v by its handle, %v with another creation time; want true, false, false", p.Pid,
			runsOn(p.Pid, p.Born, never), runsOn(p.Pid, p.Born, hasEnded), runsOn(p.Pid, p.Born+1, never))
	}
}

// TestAJobsTreesEndWaitsForEachProcessToHaveEnded: the end of a job's tree goes on asking until the
// killed process is said to have ended, the fourth ask, a millisecond apart, and Alive is then empty.
// One that is never said to have ended is waited for as long as settle says, and is then in Signalled
// and in Alive, with the error that counts it. The answers are planted and the clock is synctest's.
//
// What it costs when this fails: EndTreeID returns while a killed process still runs, or never
// returns for one stuck in its exit, or does not say that it is there.
func TestAJobsTreesEndWaitsForEachProcessToHaveEnded(t *testing.T) {
	t.Parallel()
	t.Run("ended at the fourth ask", func(t *testing.T) {
		t.Parallel()
		id, _, _ := heldJob(t)
		synctest.Test(t, func(t *testing.T) {
			e, from := endedAfter{no: 3}, time.Now()
			end, err := endJobTree(id, endSettle, e.ended)
			if took := time.Since(from); err != nil || len(end.Alive) != 0 || e.reads < 4 || took != 3*time.Millisecond {
				t.Errorf("the end: %+v, %v, after %v and %d asks; want Alive empty, no error, 3ms and 4 asks or more", end, err, took, e.reads)
			}
		})
	})
	t.Run("never ended", func(t *testing.T) {
		t.Parallel()
		id, _, p := heldJob(t)
		synctest.Test(t, func(t *testing.T) {
			from := time.Now()
			end, err := endJobTree(id, endSettle, never)
			if took := time.Since(from); !errors.Is(err, errTreeLives) || !slices.Equal(end.Signalled, []TreeProcess{p}) || !slices.Equal(end.Alive, []TreeProcess{p}) || took != endSettle {
				t.Errorf("the end: %+v, %v, after %v; want %+v in Signalled and in Alive, errTreeLives and %v", end, err, took, p, endSettle)
			}
		})
	})
}

// TestForegroundsWaitsAfterItsProgramShareOneBound: what Foreground does once its leader has exited, on
// a tree whose process stands in for one stuck in its exit, takes endSettle in all, however its waits
// divide it: where the context's end had ended the tree and neither the job's count nor the process
// ever says it is done; where the program left the process and it never ends; and where that process
// ends two seconds in and the job's count never empties. The answers are planted and the clock is
// synctest's. The process is Left in each, with the error where it is still there.
//
// What it costs when this fails: Foreground on Windows takes twice the time its doc gives.
func TestForegroundsWaitsAfterItsProgramShareOneBound(t *testing.T) {
	t.Parallel()
	late := endedAfter{no: 2000}
	for _, c := range []struct {
		name   string
		killed bool
		ended  func(windows.Handle) bool
		lives  bool
	}{
		{"both waits stuck after the context's end", true, never, true},
		{"the process left never ends", false, never, true},
		{"the process left ends and the job never empties", false, late.ended, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			id, job, _ := heldJob(t)
			synctest.Test(t, func(t *testing.T) {
				from := time.Now()
				left, err := foreRest(t.Context(), id, job, 0, c.killed, foreWatch{live: alwaysOne, ended: c.ended})
				if took := time.Since(from); !left || errors.Is(err, errTreeLives) != c.lives || !c.lives && err != nil || took != endSettle {
					t.Errorf("left %v, %v, after %v; want left, errTreeLives %v and %v", left, err, took, c.lives, endSettle)
				}
			})
		})
	}
}

// TestForegroundsKillIsSentThoughItsFirstWaitTookTheWholeBound: the tree is noted as ended by the
// context's end, its process runs on, and the job's planted count never empties, so the first wait
// takes all of endSettle. The process is ended all the same, which its own handle says, and is Left.
//
// What it costs when this fails: a process the first kill missed runs on once Foreground has
// returned, with nothing left to end it.
func TestForegroundsKillIsSentThoughItsFirstWaitTookTheWholeBound(t *testing.T) {
	t.Parallel()
	id, job, p := heldJob(t)
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(p.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	synctest.Test(t, func(t *testing.T) {
		from := time.Now()
		left, err := foreRest(t.Context(), id, job, 0, true, foreWatch{live: alwaysOne, ended: hasEnded})
		// A process that is still in its exit when Alive is read, with no wait left, is errTreeLives.
		if took := time.Since(from); !left || err != nil && !errors.Is(err, errTreeLives) || took != endSettle {
			t.Errorf("left %v, %v, after %v; want left, no error but errTreeLives, and %v", left, err, took, endSettle)
		}
	})
	ended(t, "the process Foreground ended with no wait left", []windows.Handle{h})
}
