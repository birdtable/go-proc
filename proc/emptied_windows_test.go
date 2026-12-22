package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a row ends the job it made by the job's own handle, and reads whether a process it opened has ended
)

// errPlanted is a count of a job's processes that cannot be read, planted.
var errPlanted = errors.New("the count cannot be read")

// planted is a job's count of active processes a test gives: held processes for the first of its
// reads, then none, or err at every read. reads is how many reads were made.
type planted struct {
	held  int
	err   error
	reads int
}

// live is the count, as emptiedBy reads it.
func (p *planted) live() (int, error) {
	p.reads++
	switch {
	case p.err != nil:
		return 0, p.err
	case p.reads <= p.held:
		return 1, nil
	}
	return 0, nil
}

// TestEmptiedWaitsForTheJobsCountAndNoLongerThanItsBound: emptiedBy goes on reading a count that
// holds a process, emptyPause apart, and returns at the first that holds none; at a count that is never
// none it returns once endSettle has passed; and at one that cannot be read, or that is none at
// once, it returns at that one read. The counts are planted and the clock is synctest's. A count
// still read at twice the bound is given as none, so a wait with no bound fails here and does not
// hang.
//
// What it costs when this fails: Run on Windows returns while a process it killed still runs, or
// never returns for one that will not end.
func TestEmptiedWaitsForTheJobsCountAndNoLongerThanItsBound(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		count planted
		reads int
		took  time.Duration
	}{
		{"none at once", planted{}, 1, 0},
		{"none at the fourth read", planted{held: 3}, 4, 3 * emptyPause},
		{"never none", planted{held: 1 << 30}, 0, endSettle},
		{"not read", planted{err: errPlanted}, 1, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				from := time.Now()
				emptiedBy(func() (int, error) {
					if time.Since(from) > 2*endSettle {
						return 0, nil
					}
					return c.count.live()
				}, from.Add(endSettle))
				if took := time.Since(from); took != c.took || c.reads != 0 && c.count.reads != c.reads {
					t.Errorf("emptiedBy took %v and %d reads, want %v and %d reads (0 is any number)", took, c.count.reads, c.took, c.reads)
				}
			})
		})
	}
}

// emptying starts the helper of mode with args in a group whose wait reads live as its job's count,
// ended with the test.
func emptying(t *testing.T, live func() (int, error), mode string, args ...string) *group {
	t.Helper()
	g, err := grouped(prepare(t.Context(), helperCmd(t, mode, args...), Bare()), 0, drainWait, Limits{}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.stop() })
	g.live = live
	if err := g.start(t.Context()); err != nil {
		t.Fatal(err)
	}
	return g
}

// TestARunsWaitReadsItsJobsCountOnlyAfterAKill: the group's wait goes on until its job's planted
// count holds no process, the fourth read, where a cancel ended the job, where the kill a grace left
// for later did, and where the program exited and left a worker, which is Left still; it makes one
// read of a count that cannot be read; and where the tree ended by itself it makes none.
//
// What it costs when this fails: Run on Windows returns while a process it killed still runs, on one
// of the ways a job is ended; or every run, of a tree that ended by itself too, takes longer.
func TestARunsWaitReadsItsJobsCountOnlyAfterAKill(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		args  []string
		end   func(*group) error
		count planted
		reads int
		left  bool
	}{
		{"a cancel ended the job", []string{"hold"}, (*group).cancel, planted{held: 3}, 4, false},
		{"the kill a grace left for later ended the job", []string{"hold"}, (*group).kill, planted{held: 3}, 4, false},
		{"the program left a worker", []string{"leave"}, nil, planted{held: 3}, 4, true},
		{"a cancel ended the job, its count not read", []string{"hold"}, (*group).cancel, planted{err: errPlanted}, 1, false},
		{"the tree ended by itself", []string{"write", "0", "0", "exit"}, nil, planted{held: 3}, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			g := emptying(t, c.count.live, c.args[0], c.args[1:]...)
			if c.end != nil {
				if err := c.end(g); err != nil {
					t.Fatal(err)
				}
			}
			killed, _ := g.wait()
			if killed != nil || c.count.reads != c.reads || g.leftOver() != c.left {
				t.Errorf("the group's wait: %v, %d reads of the job's count, Left %v, Held %+v; want no error, %d reads and Left %v", killed, c.count.reads, g.leftOver(), g.heldOver(), c.reads, c.left)
			}
		})
	}
}

// TestAProcessLateToEndAfterAKillIsNotLeft: a program that left a worker running has exited, and its
// job is noted as killed, which stands in for a kill the worker is late to obey: the worker runs on
// until the third read of the job's count, which ends the job by its handle, and each read is the
// job's own count. The group's wait then reads Left false and Held nil, as what is left is read only
// once the count holds none.
//
// What it costs when this fails: a run ended at its Timeout or by its context reads Left true, Held
// naming a process the kill had ended and that was gone a moment later.
func TestAProcessLateToEndAfterAKillIsNotLeft(t *testing.T) {
	t.Parallel()
	var g *group
	reads := 0
	g = emptying(t, func() (int, error) {
		if reads++; reads == 3 {
			if err := windows.TerminateJobObject(g.job, 1); err != nil {
				return 0, fmt.Errorf("ending the job at the third read: %w", err)
			}
		}
		return liveOf(g.job)()
	}, "leave")
	g.mu.Lock()
	g.killed = true
	g.mu.Unlock()
	killed, waited := g.wait()
	if killed != nil || waited != nil || reads < 3 || g.leftOver() || g.heldOver() != nil {
		t.Errorf("the group's wait: %v, %v, %d reads of the job's count, Left %v, Held %+v; want no error, 3 reads or more, Left false and Held nil", killed, waited, reads, g.leftOver(), g.heldOver())
	}
}

// TestAProcessThatOutlivesTheBoundIsLeft: as the row before, but the worker runs on past the bound:
// the group's wait returns with no error, Left true and the worker Held's one entry, and it waited
// once, not once before it read what is left and again after. The wait's stop ends the worker, by
// the job.
//
// What it costs when this fails: Run on Windows reads Left false though a process it could not end
// runs on, or waits its bound twice for it.
func TestAProcessThatOutlivesTheBoundIsLeft(t *testing.T) {
	t.Parallel()
	var g *group
	var first, last time.Time
	g = emptying(t, func() (int, error) {
		last = time.Now()
		if first.IsZero() {
			first = last
		}
		return liveOf(g.job)()
	}, "leave")
	g.mu.Lock()
	g.killed = true
	g.mu.Unlock()
	from := time.Now()
	killed, waited := g.wait()
	took := time.Since(from)
	held := g.heldOver()
	if killed != nil || waited != nil || !g.leftOver() || len(held) != 1 || held[0].Why != HeldNotNamed {
		t.Errorf("the group's wait: %v, %v, Left %v, Held %+v; want no error, Left true and the worker alone", killed, waited, g.leftOver(), held)
	}
	if span := last.Sub(first); took < endSettle || span >= 2*endSettle {
		t.Errorf("the group's wait took %v, its reads of the job's count %v from the first to the last; want %v at least, and one bound's reads", took, span, endSettle)
	}
}

// TestAKilledGrandchildWritesNothingOnceRunHasReturned: a process the run's program started appends
// to a file without a pause. The run's kill ends it, where the program exits and leaves it, Left
// true, and where the run's context ends while both run, Left false. The file is as long once that
// process's own handle says it has ended as it was when Run returned.
//
// What it costs when this fails: a caller that reads, moves or removes what the program's tree wrote,
// once Run has returned, races a process that still writes it.
func TestAKilledGrandchildWritesNothingOnceRunHasReturned(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, then string
		left       bool
	}{
		{"the program exits and leaves it", "exit", true},
		{"the context ends while both run", "hold", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := watching(t)
			file := filepath.Join(t.TempDir(), "scribbled")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			type returned struct {
				ran
				size int64
				stat error
			}
			done := make(chan returned, 1)
			cmd := helperCmd(t, "pipe-scribble", w.name, c.then, file)
			go func() {
				var r returned
				r.res, r.err = Run(ctx, cmd)
				r.size, r.stat = sizeOf(file)
				done <- r
			}()
			hs := w.opened(t)
			if c.then == "hold" {
				cancel()
			}
			r := <-done
			ended(t, c.name, hs)
			size, err := sizeOf(file)
			if r.stat != nil || err != nil || r.size == 0 || size != r.size {
				t.Errorf("the file held %d bytes (%v) when Run returned and %d (%v) once its writer had ended, want the same, above 0", r.size, r.stat, size, err)
			}
			if cut := c.then == "hold"; cut != endedWith(r.err, WhyCancelled) || !cut && r.err != nil || r.res.Left != c.left {
				t.Errorf("Run: %v, Left %v, Held %+v, stderr %q; want Left %v, and WhyCancelled where the context ended and no error where not", r.err, r.res.Left, r.res.Held, r.res.Stderr, c.left)
			}
		})
	}
}

// sizeOf is how many bytes file holds, read by a handle of its own: a folder's entry may lag behind
// what was written.
func sizeOf(file string) (int64, error) {
	f, err := os.Open(file)
	if err != nil {
		return 0, fmt.Errorf("opening what the grandchild wrote: %w", err)
	}
	fi, err := f.Stat()
	if err = errors.Join(err, f.Close()); err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

// heldJob starts a helper that holds as a tree, ended with the test, and gives its id, its job and
// the one process in it, by its pid and its creation time.
func heldJob(t *testing.T) (TreeID, windows.Handle, TreeProcess) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tree, err := Start(Detached{Path: exe, Args: []string{helperMode + "hold-while", strconv.Itoa(os.Getpid())}})
	if err != nil {
		t.Fatal(err)
	}
	job, err := treeJob(tree.ID, thisSession, jobQuery|jobTerminate)
	if err != nil {
		t.Fatal(errors.Join(err, Stop(tree.ID)))
	}
	t.Cleanup(func() {
		_ = windows.TerminateJobObject(job, 1)
		_ = windows.CloseHandle(job)
		_, _ = tree.Leader.Wait()
	})
	pid := tree.Leader.Pid()
	born, _, err := createdAt(pid)
	if err != nil {
		t.Fatal(err)
	}
	return tree.ID, job, TreeProcess{Pid: pid, Born: born}
}

// TestForegroundsEndWaitsForItsJobToEmpty: what Foreground does once its leader has exited, on a tree
// Start made, whose process stands in for one the leader left. Where the context's end had ended the
// tree and that process is late to end, until the third read of the job's count, which ends the job
// by its handle, it is not left; where it had not, the process is left, ended, and the job's planted
// count is read until it holds none, the fourth read; and a job that holds nothing is not left and
// its count is not read.
//
// What it costs when this fails: Foreground on Windows returns while a process it ended still runs,
// says one that was only late to end was left, or takes longer for a tree that ended by itself.
func TestForegroundsEndWaitsForItsJobToEmpty(t *testing.T) {
	t.Parallel()
	t.Run("late to end after the context's end", func(t *testing.T) {
		t.Parallel()
		id, job, _ := heldJob(t)
		reads := 0
		left, err := foreRest(t.Context(), id, job, 0, true, foreWatch{ended: hasEnded, live: func() (int, error) {
			if reads++; reads == 3 {
				if err := windows.TerminateJobObject(job, 1); err != nil {
					return 0, fmt.Errorf("ending the job at the third read: %w", err)
				}
			}
			return liveOf(job)()
		}})
		if left || err != nil || reads < 3 {
			t.Errorf("left %v, %v, after %d reads of the job's count; want not left, no error and 3 reads or more", left, err, reads)
		}
	})
	t.Run("left by the leader", func(t *testing.T) {
		t.Parallel()
		id, job, _ := heldJob(t)
		count := planted{held: 3}
		if left, err := foreRest(t.Context(), id, job, 0, false, foreWatch{live: count.live, ended: hasEnded}); !left || err != nil || count.reads != 4 {
			t.Errorf("left %v, %v, after %d reads of the job's count; want left, no error and 4 reads", left, err, count.reads)
		}
	})
	t.Run("nothing left", func(t *testing.T) {
		t.Parallel()
		name := jobName()
		id, errID := sessionTree(name)
		job, errJob := createJob(name)
		if err := errors.Join(errID, errJob); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = windows.CloseHandle(job) }()
		count := planted{held: 3}
		if left, err := foreRest(t.Context(), id, job, 0, false, foreWatch{live: count.live, ended: hasEnded}); left || err != nil || count.reads != 0 {
			t.Errorf("left %v, %v, after %d reads of the job's count; want not left, no error and no read", left, err, count.reads)
		}
	})
}
