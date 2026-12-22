package proc

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a row plants what a process's handle says, and reads whose handle it is
)

// TestARunsWaitAsksEachProcessItKilledUntilItHasEnded: once the job's planted count holds no process,
// or cannot be read, the group's wait goes on asking the processes it killed until each is said to
// have ended, which is no for three asks, where a cancel ended the job, where the kill a grace left
// for later did, and where the program exited and left a worker, which is Left still. Where the tree
// ended by itself it asks nothing.
//
// What it costs when this fails: Run on Windows returns while a process it killed, which its job no
// longer counts, can still write to a file.
func TestARunsWaitAsksEachProcessItKilledUntilItHasEnded(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		args  []string
		end   func(*group) error
		count planted
		reads int
		asked bool
		left  bool
	}{
		{"a cancel ended the job", []string{"hold"}, (*group).cancel, planted{held: 3}, 4, true, false},
		{"the kill a grace left for later ended the job", []string{"hold"}, (*group).kill, planted{held: 3}, 4, true, false},
		{"the program left a worker", []string{"leave"}, nil, planted{held: 3}, 4, true, true},
		{"a cancel ended the job, its count not read", []string{"hold"}, (*group).cancel, planted{err: errPlanted}, 1, true, false},
		{"the tree ended by itself", []string{"write", "0", "0", "exit"}, nil, planted{}, 0, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			g := emptying(t, c.count.live, c.args[0], c.args[1:]...)
			e, before := endedAfter{no: 3}, 0
			g.over = func(h windows.Handle) bool {
				if c.count.reads < c.reads {
					before++
				}
				return e.ended(h)
			}
			if c.end != nil {
				if err := c.end(g); err != nil {
					t.Fatal(err)
				}
			}
			killed, _ := g.wait()
			if killed != nil || c.count.reads != c.reads || before != 0 || c.asked != (e.reads >= 4) || !c.asked && e.reads != 0 || g.leftOver() != c.left {
				t.Errorf("the group's wait: %v, %d reads of the job's count, %d asks of its processes, %d of them before the last read, Left %v, Held %+v; want no error, %d reads, then 4 asks or more: %v, none where not, and Left %v",
					killed, c.count.reads, e.reads, before, g.leftOver(), g.heldOver(), c.reads, c.asked, c.left)
			}
		})
	}
}

// TestAKilledProcessNeverSaidToHaveEndedIsLeft: the job's planted count holds no process, and no
// process the group killed is ever said to have ended. The group's wait returns with no error once
// endSettle has passed, waited once, with Left true and each such process in Held once: where a
// cancel ended the job, HeldNotEnded, and where the program exited and left a worker.
//
// What it costs when this fails: Run on Windows says that nothing is left, or never returns, when a
// process it killed is stuck in its exit.
func TestAKilledProcessNeverSaidToHaveEndedIsLeft(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, mode string
		end        func(*group) error
	}{
		{"a cancel ended the job", "hold", (*group).cancel},
		{"the program left a worker", "leave", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			g := emptying(t, (&planted{}).live, c.mode)
			asked := map[int]bool{}
			var first, last time.Time
			g.over = func(h windows.Handle) bool {
				last = time.Now()
				if first.IsZero() {
					first = last
				}
				pid, err := windows.GetProcessId(h)
				if err != nil {
					t.Errorf("reading whose handle was asked: %v", err)
				}
				asked[int(pid)] = true
				return false
			}
			if c.end != nil {
				if err := c.end(g); err != nil {
					t.Fatal(err)
				}
			}
			from := time.Now()
			killed, _ := g.wait()
			took, span, held := time.Since(from), last.Sub(first), g.heldOver()
			if killed != nil || !g.leftOver() || len(asked) == 0 || took < endSettle || span >= 2*endSettle {
				t.Errorf("the group's wait: %v after %v, asks of %d processes over %v, Left %v; want no error, %v at least, one bound's asks and Left true", killed, took, len(asked), span, g.leftOver(), endSettle)
			}
			for pid := range asked {
				named := slices.DeleteFunc(slices.Clone(held), func(p HeldProcess) bool { return p.Pid != pid })
				if len(named) != 1 || c.end != nil && named[0].Why != HeldNotEnded {
					t.Errorf("Held %+v names process %d, never said to have ended, %d times; want once, and %s after a cancel", held, pid, len(named), HeldNotEnded)
				}
			}
		})
	}
}

// TestMoreProcessesThanOneWaitTakesAreEachWaitedFor: of more processes than one wait call of Windows
// takes, each is asked until it is said to have ended, the last as the first, and none is held; and
// where the last never is, it alone is held, once the bound has passed. The answers are planted, the
// handles name nothing, and the clock is synctest's.
//
// What it costs when this fails: a run that killed a large tree returns while a part of it runs.
func TestMoreProcessesThanOneWaitTakesAreEachWaitedFor(t *testing.T) {
	t.Parallel()
	const many = maxWaitObjects + 6
	kept := make([]keptProcess, many)
	for i := range kept {
		kept[i] = keptProcess{pid: i + 1, h: windows.Handle(i + 1)}
	}
	for _, c := range []struct {
		name  string
		stuck windows.Handle
		held  []HeldProcess
		took  time.Duration
	}{
		{"each ends", 0, nil, 3 * many * emptyPause},
		{"the last never ends", many, []HeldProcess{{Pid: many, Why: HeldNotEnded}}, endSettle},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				from, asks := time.Now(), map[windows.Handle]int{}
				held := unended(kept, func(h windows.Handle) bool {
					asks[h]++
					return asks[h] > 3 && h != c.stuck
				}, from.Add(endSettle))
				if took := time.Since(from); took != c.took || len(asks) != many || !slices.Equal(held, c.held) {
					t.Errorf("the wait for %d processes: %v, %d asked, %+v held; want %v, each asked and %+v held", many, took, len(asks), held, c.took, c.held)
				}
			})
		})
	}
}

// TestAProcessOutsideTheJobIsNotKept: of two processes that run, each in a job of its own, and both
// listed as if by the first job, that job's alone is kept, once though it is listed twice: the other
// stands in for one that took the pid of a process of the job that had ended.
//
// What it costs when this fails: a run waits, up to its bound, for a process that is not of its tree,
// and says that it is left.
func TestAProcessOutsideTheJobIsNotKept(t *testing.T) {
	t.Parallel()
	_, job, in := heldJob(t)
	_, _, out := heldJob(t)
	kept := keepEach(job, []int{out.Pid, in.Pid, in.Pid}, nil)
	t.Cleanup(func() {
		for _, k := range kept {
			_ = windows.CloseHandle(k.h)
		}
	})
	if len(kept) != 1 || kept[0].pid != in.Pid {
		t.Errorf("kept %+v of process %d, in the job and listed twice, and %d, in another; want the first alone, once", kept, in.Pid, out.Pid)
	}
}
