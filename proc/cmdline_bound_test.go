//go:build darwin || linux || windows

package proc

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// boundSlack is what a row allows a listing past the waits it is owed, on a loaded runner.
const boundSlack = 2 * time.Second

// stalled is a read of a pid that blocks until release is closed, or ten of bound pass, so a
// listing that waits on it whole returns late, not never: then it gives argv.
func stalled(release <-chan struct{}, bound time.Duration, argv []string) func() ([]string, bool) {
	return func() ([]string, bool) {
		t := time.NewTimer(10 * bound)
		defer t.Stop()
		select {
		case <-release:
		case <-t.C:
		}
		return argv, true
	}
}

// at is a read of pid that gives "p<pid>" at once.
func at(pid int) func() ([]string, bool) {
	return func() ([]string, bool) { return []string{"p" + strconv.Itoa(pid)}, true }
}

// cmdlinePids is the pids of list, in its order.
func cmdlinePids(list []Cmdline) []int {
	pids := make([]int, 0, len(list))
	for _, e := range list {
		pids = append(pids, e.Pid)
	}
	return pids
}

// unreadOf is the pids err names unread, and whether it names any.
func unreadOf(err error) ([]int, bool) {
	var u *CmdlinesUnreadError
	if !errors.As(err, &u) || !errors.Is(err, ErrCmdlinesUnread) {
		return nil, false
	}
	return u.Pids, true
}

// ctxErrOf is whether err matches context.Canceled or context.DeadlineExceeded.
func ctxErrOf(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// TestCmdlinesLeavesAReadPastItsBoundUnreadAndReadsTheRest: a listing whose read of pid 3 stalls
// returns, once the bound has passed and within it and the slack, every other pid read, and an error
// matching ErrCmdlinesUnread, and not ErrCmdlinesBudget, that names pid 3 alone. The bound is a
// second and the cap 64, written out, and the error's text names 16 pids and counts the rest.
//
// What it costs when this fails: one process whose argument pages are slow to read holds every
// listing for as long as it stalls, as skein's start was held past its own 5 s bound on a hosted
// macOS runner and refused; or a stalled process is left out as if it had ended, and a caller takes
// a process that runs for one that is gone.
func TestCmdlinesLeavesAReadPastItsBoundUnreadAndReadsTheRest(t *testing.T) {
	t.Parallel()
	if cmdlineReads.bound != time.Second || cmdlineReads.max != 64 {
		t.Errorf("Cmdlines' reads are bound at %v and capped at %d; want 1s and 64", cmdlineReads.bound, cmdlineReads.max)
	}
	g := &readGate{bound: cmdlineReadBound, max: cmdlineReadsMax}
	release := make(chan struct{})
	t.Cleanup(func() { close(release); g.ended.Wait() })
	start := func(pid int) func() ([]string, bool) {
		if pid == 3 {
			return stalled(release, g.bound, []string{"stalled"})
		}
		return at(pid)
	}
	began := time.Now()
	list, err := listCmdlines(t.Context(), g, []int{5, 3, 1, 4, 2}, start)
	took := time.Since(began)
	if got := cmdlinePids(list); !slices.Equal(got, []int{1, 2, 4, 5}) {
		t.Errorf("a listing beside a stalled pid 3 kept pids %v; want 1, 2, 4 and 5", got)
	}
	if pids, ok := unreadOf(err); !ok || !slices.Equal(pids, []int{3}) || errors.Is(err, ErrCmdlinesBudget) || ctxErrOf(err) {
		t.Errorf("a listing beside a stalled pid 3 gave %v; want ErrCmdlinesUnread naming pid 3 alone, and not ErrCmdlinesBudget or a context's error", err)
	}
	if took < g.bound || took > g.bound+boundSlack {
		t.Errorf("a listing beside a stalled pid took %v; want its bound, %v, and no more than %v past it", took, g.bound, boundSlack)
	}
	many := &CmdlinesUnreadError{}
	for pid := 1; pid <= 20; pid++ {
		many.Pids = append(many.Pids, pid)
	}
	if text := many.Error(); !strings.HasSuffix(text, " 15, 16 and 4 more") || strings.Contains(text, " 17") {
		t.Errorf("the error naming 20 unread pids reads %q; want the first 16 named and 4 more counted", text)
	}
}

// TestCmdlinesASecondListingBesideALeftReadNeitherWaitsNorReadsAgain: two listings begun together
// beside a stalled pid 3 both return within the bound and the slack, each naming pid 3 unread, with
// one read of it begun between them; a third begun after them, while that read still runs, returns
// within half the bound, naming pid 3, and begins no read of it. Once the stalled read returns, what
// it gave is in no listing: the next reads pid 3 again, and keeps that read's arguments.
//
// What it costs when this fails: a listing begun beside one that left a stalled pid waits its own
// bound on it again, so each caller pays a second per stalled pid however many listings run; or each
// listing begins one more read of the stalled pid, each holding a goroutine for as long as the kernel
// holds it; or a later listing keeps arguments read long before it began.
func TestCmdlinesASecondListingBesideALeftReadNeitherWaitsNorReadsAgain(t *testing.T) {
	t.Parallel()
	g := &readGate{bound: cmdlineReadBound, max: cmdlineReadsMax}
	release := make(chan struct{})
	released := sync.OnceFunc(func() { close(release) })
	t.Cleanup(func() { released(); g.ended.Wait() })
	var reads atomic.Int32
	start := func(pid int) func() ([]string, bool) {
		if pid != 3 {
			return func() ([]string, bool) { return []string{"p" + strconv.Itoa(pid)}, true }
		}
		if reads.Add(1) == 1 {
			return stalled(release, g.bound, []string{"late"})
		}
		return func() ([]string, bool) { return []string{"fresh"}, true }
	}
	type listing struct {
		list []Cmdline
		err  error
		took time.Duration
	}
	list := func() listing {
		began := time.Now()
		l, err := listCmdlines(t.Context(), g, []int{1, 2, 3, 4}, start)
		return listing{l, err, time.Since(began)}
	}
	var both [2]listing
	var wg sync.WaitGroup
	for i := range both {
		wg.Go(func() { both[i] = list() })
	}
	wg.Wait()
	for i, l := range both {
		if pids, ok := unreadOf(l.err); !ok || !slices.Equal(pids, []int{3}) || !slices.Equal(cmdlinePids(l.list), []int{1, 2, 4}) {
			t.Errorf("listing %d of two begun together beside a stalled pid 3 kept %v with %v; want 1, 2 and 4 with pid 3 unread", i+1, cmdlinePids(l.list), l.err)
		}
		if l.took > g.bound+boundSlack {
			t.Errorf("listing %d of two begun together beside a stalled pid took %v; want no more than %v past the bound", i+1, l.took, boundSlack)
		}
	}
	third := list()
	if pids, ok := unreadOf(third.err); !ok || !slices.Equal(pids, []int{3}) || third.took > g.bound/2 {
		t.Errorf("a listing begun after two that left a stalled pid 3 took %v with %v; want pid 3 unread at once, within %v", third.took, third.err, g.bound/2)
	}
	if n := reads.Load(); n != 1 {
		t.Errorf("three listings beside a stalled pid began %d reads of it; want 1", n)
	}
	released()
	g.ended.Wait()
	after := list()
	if after.err != nil || !slices.Equal(cmdlinePids(after.list), []int{1, 2, 3, 4}) || after.list[2].Argv[0] != "fresh" {
		t.Errorf("a listing once the stalled read returned kept %v with %v; want pid 3 read again, its arguments the new read's", after.list, after.err)
	}
}

// TestCmdlinesASecondListingWithinAReadsBoundTakesThatReadsArguments: a listing begun while
// another's read of pid 3 runs, within its bound, waits on that read and keeps the arguments it
// gives, as the first listing does, with one read of pid 3 begun between them and no error in
// either.
//
// What it costs when this fails: two listings side by side each begin a read of the same process,
// so a slow process is read twice over; or the second names unread a process the first read in
// time, and a caller takes a process that runs for one it can't know.
func TestCmdlinesASecondListingWithinAReadsBoundTakesThatReadsArguments(t *testing.T) {
	t.Parallel()
	g := &readGate{bound: cmdlineReadBound, max: cmdlineReadsMax}
	release := make(chan struct{})
	released := sync.OnceFunc(func() { close(release) })
	t.Cleanup(func() { released(); g.ended.Wait() })
	begun := make(chan struct{})
	var reads atomic.Int32
	start := func(int) func() ([]string, bool) {
		if reads.Add(1) > 1 {
			return func() ([]string, bool) { return []string{"second"}, true }
		}
		read := stalled(release, g.bound, []string{"shared"})
		return func() ([]string, bool) { close(begun); return read() }
	}
	type listing struct {
		list []Cmdline
		err  error
	}
	var both [2]listing
	var wg sync.WaitGroup
	wg.Go(func() { l, err := listCmdlines(t.Context(), g, []int{3}, start); both[0] = listing{l, err} })
	<-begun
	time.AfterFunc(g.bound/2, released)
	wg.Go(func() { l, err := listCmdlines(t.Context(), g, []int{3}, start); both[1] = listing{l, err} })
	wg.Wait()
	for i, l := range both {
		if l.err != nil || len(l.list) != 1 || l.list[0].Pid != 3 || !slices.Equal(l.list[0].Argv, []string{"shared"}) {
			t.Errorf("listing %d of two, the second begun within the first's read of pid 3, kept %v with %v; want pid 3 with the arguments that read gave, [shared], and no error", i+1, l.list, l.err)
		}
	}
	if n := reads.Load(); n != 1 {
		t.Errorf("two listings, the second begun within the first's read of pid 3, began %d reads of it; want 1", n)
	}
	if len(both[0].list) == 1 && len(both[1].list) == 1 && len(both[0].list[0].Argv) > 0 &&
		len(both[1].list[0].Argv) > 0 && &both[0].list[0].Argv[0] == &both[1].list[0].Argv[0] {
		t.Errorf("two listings that took one read of pid 3 share its Argv; want each its own copy")
	}
}

// TestCmdlinesBeginNoReadPastTheirCapAndLeaveEachPidPastItUnread: with reads capped at 4, a listing
// of 8 stalled pids begins 4 reads, one at a time, and names all 8 unread, the last 4 at once; a
// listing begun while those 4 run names its one pid unread and begins no read; once they return, a
// listing reads that pid.
//
// What it costs when this fails: each stalled process, or each listing beside one, begins a read
// that a kernel holds with no end, so a process whose callers list often gathers goroutines and
// memory without a bound.
func TestCmdlinesBeginNoReadPastTheirCapAndLeaveEachPidPastItUnread(t *testing.T) {
	t.Parallel()
	g := &readGate{bound: 100 * time.Millisecond, max: 4}
	release := make(chan struct{})
	released := sync.OnceFunc(func() { close(release) })
	t.Cleanup(func() { released(); g.ended.Wait() })
	var begun atomic.Int32
	start := func(pid int) func() ([]string, bool) {
		begun.Add(1)
		if pid <= 8 {
			return stalled(release, g.bound, []string{"stalled"})
		}
		return func() ([]string, bool) { return []string{"p" + strconv.Itoa(pid)}, true }
	}
	all := []int{1, 2, 3, 4, 5, 6, 7, 8}
	began := time.Now()
	list, err := listCmdlines(t.Context(), g, slices.Clone(all), start)
	took := time.Since(began)
	if pids, ok := unreadOf(err); !ok || !slices.Equal(pids, all) || len(list) != 0 {
		t.Errorf("a listing of 8 stalled pids capped at 4 kept %v with %v; want none, and all 8 unread", cmdlinePids(list), err)
	}
	if n := begun.Load(); n != 4 {
		t.Errorf("a listing of 8 stalled pids capped at 4 began %d reads; want 4", n)
	}
	if took > 4*g.bound+boundSlack {
		t.Errorf("a listing of 8 stalled pids capped at 4 took %v; want 4 bounds of %v and no more than %v past them", took, g.bound, boundSlack)
	}
	list, err = listCmdlines(t.Context(), g, []int{9}, start)
	if pids, ok := unreadOf(err); !ok || !slices.Equal(pids, []int{9}) || len(list) != 0 || begun.Load() != 4 {
		t.Errorf("a listing of pid 9 while 4 reads run, capped at 4, kept %v with %v and began %d reads in all; want pid 9 unread and 4", cmdlinePids(list), err, begun.Load())
	}
	released()
	g.ended.Wait()
	list, err = listCmdlines(t.Context(), g, []int{9}, start)
	if err != nil || !slices.Equal(cmdlinePids(list), []int{9}) {
		t.Errorf("a listing of pid 9 once the stalled reads returned kept %v with %v; want pid 9 read", cmdlinePids(list), err)
	}
}

// TestCmdlinesWithNoDeadlineReadsPastACapFullOfLiveReads: with reads capped at 4 and a bound of an
// hour, a listing with a deadline whose reads of pids 1 to 4 are held, and waited on, fills the cap;
// a listing of pid 9 with no deadline, begun then, begins its read past the cap and keeps pid 9 with
// no error, 5 reads begun in all. The same holds where the 4 held reads are past their bound, as a
// read past a second is, the deadline listing still waiting on them. Once that listing is cancelled,
// leaving the 4 held reads, a listing of pid 10 with no deadline names it unread at once and begins no
// read, 5 begun in all.
//
// What it costs when this fails: Cmdlines beside a CmdlinesContext listing with a deadline names
// unread, at once, each process that finds the cap full of that listing's live reads, slower than a
// second or not, where v0.36.0 read it, and skein refuses a start for a process it could have known;
// or reads past the cap begin beside reads every listing has left, and gather without a bound.
func TestCmdlinesWithNoDeadlineReadsPastACapFullOfLiveReads(t *testing.T) {
	t.Parallel()
	for _, pastBound := range []bool{false, true} {
		g := &readGate{bound: time.Hour, max: 4}
		held := make(chan struct{})
		free := sync.OnceFunc(func() { close(held) })
		t.Cleanup(func() { free(); g.ended.Wait() })
		fourBegun := make(chan struct{})
		var begun atomic.Int32
		start := func(pid int) func() ([]string, bool) {
			if begun.Add(1) == 4 {
				close(fourBegun)
			}
			if pid > 4 {
				return at(pid)
			}
			return func() ([]string, bool) { <-held; return []string{"p" + strconv.Itoa(pid)}, true }
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		t.Cleanup(cancel)
		var first []Cmdline
		var firstErr error
		var wg sync.WaitGroup
		wg.Go(func() { first, firstErr = listCmdlines(ctx, g, []int{1, 2, 3, 4}, start) })
		<-fourBegun
		if pastBound {
			// The bound's end moved to the past, not waited out, so pid 9's own read, begun
			// after, keeps its hour.
			g.mu.Lock()
			for _, p := range g.running {
				p.end = time.Time{}
			}
			g.mu.Unlock()
		}
		list, err := listCmdlines(t.Context(), g, []int{9}, start)
		if n := begun.Load(); err != nil || !slices.Equal(cmdlinePids(list), []int{9}) || n != 5 {
			t.Errorf("past bound %t: a listing of pid 9 with no deadline, beside a deadline listing's 4 live reads filling a cap of 4, kept %v with %v, %d reads begun in all; want pid 9, no error, and 5", pastBound, cmdlinePids(list), err, n)
		}
		cancel()
		wg.Wait()
		if len(first) != 0 || !errors.Is(firstErr, context.Canceled) {
			t.Errorf("past bound %t: the deadline listing of pids 1 to 4, cancelled while its reads are held, kept %v with %v; want none, and context.Canceled", pastBound, cmdlinePids(first), firstErr)
		}
		list, err = listCmdlines(t.Context(), g, []int{10}, start)
		if pids, ok := unreadOf(err); !ok || !slices.Equal(pids, []int{10}) || len(list) != 0 || begun.Load() != 5 {
			t.Errorf("past bound %t: a listing of pid 10 with no deadline, beside 4 left reads filling a cap of 4, kept %v with %v, %d reads begun in all; want pid 10 unread, and 5", pastBound, cmdlinePids(list), err, begun.Load())
		}
	}
}

// TestCmdlinesWithNoDeadlineLeavesAPidUnreadBesideAReadPastItsBoundThatOnlyADeadlineListingJoined:
// with reads capped at 1 and a bound of an hour, a listing of pid 1 with no deadline begins its read,
// held, and a listing of pid 1 with a deadline joins it; the first is then cancelled, leaving pid 1
// unread with context.Canceled, so that the deadline listing alone waits on the read. Where that read
// is past its bound, as a read past a second is, a listing of pid 9 with no deadline names it unread
// at once and begins no read, 1 begun in all: a read begun with no deadline is live only within its
// bound, whoever joined it. Once the read is let end, the deadline listing keeps pid 1.
//
// What it costs when this fails: each listing with a deadline keeps live, until its deadline, the
// reads begun with none it joined, so reads past the cap begin beside them without a bound, and a
// command line blocked in the kernel holds more goroutines than the 64, fewer than 64, and one for
// each listing with no deadline that Cmdlines promises.
func TestCmdlinesWithNoDeadlineLeavesAPidUnreadBesideAReadPastItsBoundThatOnlyADeadlineListingJoined(t *testing.T) {
	t.Parallel()
	g := &readGate{bound: time.Hour, max: 1}
	held := make(chan struct{})
	free := sync.OnceFunc(func() { close(held) })
	t.Cleanup(func() { free(); g.ended.Wait() })
	oneBegun := make(chan struct{})
	var begun atomic.Int32
	start := func(pid int) func() ([]string, bool) {
		if begun.Add(1) == 1 {
			close(oneBegun)
		}
		if pid != 1 {
			return at(pid)
		}
		return func() ([]string, bool) { <-held; return []string{"p1"}, true }
	}
	untimedCtx, untimedCancel := context.WithCancel(t.Context())
	t.Cleanup(untimedCancel)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	var untimed, timed []Cmdline
	var untimedErr, timedErr error
	untimedDone := make(chan struct{})
	go func() {
		defer close(untimedDone)
		untimed, untimedErr = listCmdlines(untimedCtx, g, []int{1}, start)
	}()
	<-oneBegun
	var wg sync.WaitGroup
	wg.Go(func() { timed, timedErr = listCmdlines(ctx, g, []int{1}, start) })
	for joined := false; !joined; {
		runtime.Gosched()
		g.mu.Lock()
		joined = g.running[1].waiters == 2
		g.mu.Unlock()
	}
	untimedCancel()
	<-untimedDone
	if pids, ok := unreadOf(untimedErr); !ok || !slices.Equal(pids, []int{1}) || len(untimed) != 0 || !errors.Is(untimedErr, context.Canceled) {
		t.Errorf("the listing of pid 1 with no deadline, cancelled while its read is held, kept %v with %v; want pid 1 unread, and context.Canceled", cmdlinePids(untimed), untimedErr)
	}
	// The bound's end moved to the past, not waited out, once the listing that began the read, the one
	// whose wait reads that end, has returned.
	g.mu.Lock()
	g.running[1].end = time.Time{}
	g.mu.Unlock()
	list, err := listCmdlines(t.Context(), g, []int{9}, start)
	if pids, ok := unreadOf(err); !ok || !slices.Equal(pids, []int{9}) || len(list) != 0 || begun.Load() != 1 {
		t.Errorf("a listing of pid 9 with no deadline, beside a cap of 1 full of a read begun with none, past its bound, that a deadline listing joined, kept %v with %v, %d reads begun in all; want pid 9 unread, and 1", cmdlinePids(list), err, begun.Load())
	}
	free()
	wg.Wait()
	if timedErr != nil || !slices.Equal(cmdlinePids(timed), []int{1}) {
		t.Errorf("the listing of pid 1 with a deadline, its joined read let end, kept %v with %v; want pid 1 and no error", cmdlinePids(timed), timedErr)
	}
}

// TestCmdlinesUnreadAndPastTheBudgetCarryBoth: a listing that leaves pid 1 unread and then passes
// its budget returns the pids read before the budget with one error matching both ErrCmdlinesUnread,
// naming pid 1, and ErrCmdlinesBudget.
//
// What it costs when this fails: a caller told only of the budget takes an unread pid for one the
// budget's end left out, or one told only of the unread pid takes the partial list for every process
// past it.
func TestCmdlinesUnreadAndPastTheBudgetCarryBoth(t *testing.T) {
	t.Parallel()
	g := &readGate{bound: cmdlineReadBound, max: cmdlineReadsMax}
	release := make(chan struct{})
	t.Cleanup(func() { close(release); g.ended.Wait() })
	quarter := strings.Repeat("a", cmdlinesBudget/4-cmdlineHeader)
	start := func(pid int) func() ([]string, bool) {
		switch {
		case pid == 1:
			return stalled(release, g.bound, []string{"stalled"})
		case pid >= 100:
			return func() ([]string, bool) { return []string{""}, true }
		default:
			return func() ([]string, bool) { return []string{quarter}, true }
		}
	}
	list, err := listCmdlines(t.Context(), g, []int{100, 5, 1, 3, 4, 2}, start)
	pids, ok := unreadOf(err)
	if !ok || !slices.Equal(pids, []int{1}) || !errors.Is(err, ErrCmdlinesBudget) || !slices.Equal(cmdlinePids(list), []int{2, 3, 4, 5}) {
		t.Errorf("a listing past its budget with pid 1 unread kept %v with %v; want 2 to 5, with ErrCmdlinesUnread naming pid 1 and ErrCmdlinesBudget", cmdlinePids(list), err)
	}
}

// TestCmdlinesContextKeepsAReadPastItsBoundWithinItsDeadline: with a deadline a minute away and a
// bound of a nanosecond, a listing keeps pid 1, whose read returns only once pid 2's has begun, well
// past its bound, and pid 2, with no error: the deadline, not the bound, is what a read is waited on
// to.
//
// What it costs when this fails: on a loaded runner, where a live process's read takes past a
// second, a caller that gave the listing more time still finds that process unknown, and skein
// refuses its start, as it did 12 times on its Intel nightly.
func TestCmdlinesContextKeepsAReadPastItsBoundWithinItsDeadline(t *testing.T) {
	t.Parallel()
	g := &readGate{bound: time.Nanosecond, max: cmdlineReadsMax}
	release := make(chan struct{})
	t.Cleanup(func() { close(release); g.ended.Wait() })
	twoBegun := make(chan struct{})
	start := func(pid int) func() ([]string, bool) {
		if pid == 2 {
			return func() ([]string, bool) { close(twoBegun); return []string{"p2"}, true }
		}
		return func() ([]string, bool) {
			select {
			case <-twoBegun:
				return []string{"slow"}, true
			case <-release:
				return nil, false
			}
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	list, err := listCmdlines(ctx, g, []int{2, 1}, start)
	if err != nil || !slices.Equal(cmdlinePids(list), []int{1, 2}) || !slices.Equal(list[0].Argv, []string{"slow"}) {
		t.Errorf("a listing with a minute's deadline, whose read of pid 1 ends past its bound, kept %v with %v; want pids 1, [slow], and 2, and no error", list, err)
	}
}

// TestCmdlinesContextPidsPastAFullCapWaitForASlotAndAreRead: with a deadline a minute away, reads
// capped at 4 and a bound of a nanosecond, a listing of pids 1 to 8 whose reads of 1 to 4 are held
// until pid 5 waits for a slot, and so end past their bound, keeps all 8 with no error; pid 5 waited
// for a slot, and pids 6 to 8 were read once the reads of 1 to 4 ended. It is the cap of 64 full of
// reads each slower than a second, with a deadline.
//
// What it costs when this fails: on a loaded runner, where more processes than the cap are each slow
// to read, a caller that gave the listing a deadline finds every process past the cap unknown, which
// Cmdlines read one after another, and refuses a start for a process it could have known.
func TestCmdlinesContextPidsPastAFullCapWaitForASlotAndAreRead(t *testing.T) {
	t.Parallel()
	held := make(chan struct{})
	free := sync.OnceFunc(func() { close(held) })
	var waited []int
	g := &readGate{bound: time.Nanosecond, max: 4, full: func(pid int) {
		waited = append(waited, pid)
		if pid == 5 {
			free()
		}
	}}
	t.Cleanup(func() { free(); g.ended.Wait() })
	start := func(pid int) func() ([]string, bool) {
		if pid > 4 {
			return at(pid)
		}
		return func() ([]string, bool) { <-held; return []string{"p" + strconv.Itoa(pid)}, true }
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	all := []int{1, 2, 3, 4, 5, 6, 7, 8}
	list, err := listCmdlines(ctx, g, []int{8, 7, 6, 5, 4, 3, 2, 1}, start)
	if err != nil || !slices.Equal(cmdlinePids(list), all) {
		t.Errorf("a listing of 8 pids capped at 4, reads of 1 to 4 held until pid 5 waits for a slot, kept %v with %v; want all 8 and no error", cmdlinePids(list), err)
	}
	if len(waited) == 0 || waited[0] != 5 {
		t.Errorf("a listing of 8 pids capped at 4 waited for a slot with pids %v; want pid 5 first", waited)
	}
}

// TestCmdlinesContextWithACapFullOfStalledReadsReturnsAtItsDeadline: with reads capped at 4 and a
// bound of an hour, a listing with a deadline whose reads of pids 1 to 4 stall for good is cancelled
// once all 4 have begun, leaving them; a second listing of pids 1 to 8, with a deadline a moment
// away, begins no read, names every pid unread, waits on the left reads with pids 1 to 4 and for a
// slot with pid 5, and returns at its deadline, in an error matching ErrCmdlinesUnread and context.DeadlineExceeded.
//
// What it costs when this fails: 64 processes that stall their argument pages for good, by
// userfaultfd, hold every later listing past its caller's deadline, or each pid past the cap a
// second more; or a listing begins a second read of a stalled pid, holding a goroutine more.
func TestCmdlinesContextWithACapFullOfStalledReadsReturnsAtItsDeadline(t *testing.T) {
	t.Parallel()
	var waited []int
	g := &readGate{bound: time.Hour, max: 4, full: func(pid int) { waited = append(waited, pid) }}
	release := make(chan struct{})
	t.Cleanup(func() { close(release); g.ended.Wait() })
	first, cancelFirst := context.WithTimeout(t.Context(), time.Minute)
	defer cancelFirst()
	var begun atomic.Int32
	start := func(pid int) func() ([]string, bool) {
		if begun.Add(1) == 4 {
			cancelFirst()
		}
		return stalled(release, time.Hour, []string{"p" + strconv.Itoa(pid)})
	}
	if list, err := listCmdlines(first, g, []int{1, 2, 3, 4}, start); len(list) != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("a listing cancelled once its 4 stalled reads began kept %v with %v; want none, and context.Canceled", cmdlinePids(list), err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	all := []int{1, 2, 3, 4, 5, 6, 7, 8}
	list, err := listCmdlines(ctx, g, slices.Clone(all), start)
	if pids, ok := unreadOf(err); !ok || !slices.Equal(pids, all) || len(list) != 0 || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a listing to its deadline beside a cap full of left stalled reads kept %v with %v; want none, every pid unread, matching context.DeadlineExceeded", cmdlinePids(list), err)
	}
	if n := begun.Load(); n != 4 || !slices.Equal(waited, []int{5}) {
		t.Errorf("a listing beside a cap full of left stalled reads began %d reads in all and waited for a slot with pids %v; want 4, and pid 5 alone", n, waited)
	}
}

// TestCmdlinesALeftReadGivesItsResultToNoLaterListing: a listing with a deadline whose read of pid
// 3 is held is cancelled, leaving that read; a later listing of pids 3 and 4, whose read of pid 4
// lets the old read of pid 3 return with [old], keeps nothing of [old]. With no deadline it names pid
// 3 unread, keeps pid 4 alone, and begins no read of pid 3. With a deadline it waits for the old read
// to end, then begins its own read of pid 3, and keeps pids 3, [new], and 4 with no error. Once the
// old read has returned, a listing reads pid 3 again and keeps [new].
//
// What it costs when this fails: a process that ended while a read of it stalled, its pid then taken
// by a new process, is listed with the old process's arguments, or left out as gone where the old
// one was, for as long as the read stalls, which on Linux the old process holds by userfaultfd for as
// long as it likes: a caller takes a running process for another, or for none.
func TestCmdlinesALeftReadGivesItsResultToNoLaterListing(t *testing.T) {
	t.Parallel()
	for _, timed := range []bool{true, false} {
		g := &readGate{bound: time.Hour, max: cmdlineReadsMax}
		old := make(chan struct{})
		free := sync.OnceFunc(func() { close(old) })
		// A listing that joins the left read, the fault this guards, would wait on it for the
		// bound, an hour: a minute on, the read is let return, so the fault fails, with the
		// result dropped, and does not hang. A listing that does not join it never waits on it.
		failsafe := time.AfterFunc(time.Minute, free)
		t.Cleanup(func() { failsafe.Stop() })
		first, cancelFirst := context.WithCancel(t.Context())
		var reads atomic.Int32
		start := func(pid int) func() ([]string, bool) {
			switch {
			case pid == 4:
				return func() ([]string, bool) { free(); return []string{"p4"}, true }
			case reads.Add(1) == 1:
				cancelFirst()
				return func() ([]string, bool) { <-old; return []string{"old"}, true }
			default:
				return func() ([]string, bool) { return []string{"new"}, true }
			}
		}
		ctx := func(c context.Context) context.Context {
			if !timed {
				return c
			}
			d, cancel := context.WithTimeout(c, time.Minute)
			t.Cleanup(cancel)
			return d
		}
		if list, err := listCmdlines(ctx(first), g, []int{3}, start); len(list) != 0 || !errors.Is(err, context.Canceled) {
			t.Errorf("deadline %t: a listing cancelled while its read of pid 3 is held kept %v with %v; want none, and context.Canceled", timed, list, err)
		}
		list, err := listCmdlines(ctx(t.Context()), g, []int{4, 3}, start)
		pids, unread := unreadOf(err)
		switch {
		case slices.ContainsFunc(list, func(e Cmdline) bool { return slices.Equal(e.Argv, []string{"old"}) }):
			t.Errorf("deadline %t: a listing beside a left read of pid 3, which returns [old] meanwhile, kept %v; want nothing of [old]", timed, list)
		case timed && (err != nil || !slices.Equal(cmdlinePids(list), []int{3, 4}) || !slices.Equal(list[0].Argv, []string{"new"}) || reads.Load() != 2):
			t.Errorf("deadline %t: a listing beside a left read of pid 3, which returns [old] meanwhile, kept %v with %v, %d reads of pid 3 begun in all; want 3, [new], and 4, no error, and 2", timed, list, err, reads.Load())
		case !timed && (!unread || !slices.Equal(pids, []int{3}) || !slices.Equal(cmdlinePids(list), []int{4}) || ctxErrOf(err) || reads.Load() != 1):
			t.Errorf("deadline %t: a listing beside a left read of pid 3, which returns [old] meanwhile, kept %v with %v, %d reads of pid 3 begun in all; want pid 4 alone, pid 3 unread, and 1", timed, list, err, reads.Load())
		}
		free()
		g.ended.Wait()
		before := reads.Load()
		list, err = listCmdlines(ctx(t.Context()), g, []int{3}, start)
		if err != nil || len(list) != 1 || !slices.Equal(list[0].Argv, []string{"new"}) || reads.Load() != before+1 {
			t.Errorf("deadline %t: a listing once the left read of pid 3 returned kept %v with %v, %d reads of pid 3 begun in all; want pid 3 read again, [new], and %d", timed, list, err, reads.Load(), before+1)
		}
	}
}

// TestCmdlinesContextLeavesAPidUnreadAtItsDeadlineWhileALeftReadOfItRuns: a listing whose read of
// pid 3 stalls for good is cancelled, leaving that read; a later listing of pids 3 and 4, its
// deadline a moment away, keeps pid 4, begins no read of pid 3, and names pid 3 unread at its
// deadline, in an error matching ErrCmdlinesUnread and context.DeadlineExceeded.
//
// What it costs when this fails: a listing beside a read left stalled for good is held past its
// caller's deadline; or it begins a second read of that process while the first runs, holding a
// goroutine more; or it takes the old read's result, the old process's arguments or none.
func TestCmdlinesContextLeavesAPidUnreadAtItsDeadlineWhileALeftReadOfItRuns(t *testing.T) {
	t.Parallel()
	g := &readGate{bound: time.Hour, max: cmdlineReadsMax}
	release := make(chan struct{})
	t.Cleanup(func() { close(release); g.ended.Wait() })
	first, cancelFirst := context.WithCancel(t.Context())
	defer cancelFirst()
	var reads atomic.Int32
	start := func(pid int) func() ([]string, bool) {
		if pid == 4 {
			return at(pid)
		}
		if reads.Add(1) == 1 {
			cancelFirst()
		}
		return stalled(release, time.Hour, []string{"old"})
	}
	if list, err := listCmdlines(first, g, []int{3}, start); len(list) != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("a listing cancelled once its stalled read of pid 3 began kept %v with %v; want none, and context.Canceled", list, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	list, err := listCmdlines(ctx, g, []int{4, 3}, start)
	if pids, ok := unreadOf(err); !ok || !slices.Equal(pids, []int{3}) || !slices.Equal(cmdlinePids(list), []int{4}) || !errors.Is(err, context.DeadlineExceeded) || reads.Load() != 1 {
		t.Errorf("a listing to its deadline beside a left read of pid 3 stalled for good kept %v with %v, %d reads of pid 3 begun in all; want pid 4 alone, pid 3 unread, matching context.DeadlineExceeded, and 1", list, err, reads.Load())
	}
}

// TestCmdlinesContextJoinsAReadAnotherListingWaitsOnWithinItsBoundAlone: with deadlines, a listing
// of pids 3 and 4 begun while another listing waits on its read of pid 3 joins that read, and both
// keep the [shared] it gives, with one read of pid 3 begun; with a bound of 0, so that read is past
// it from its start, the second listing waits for that read to end, takes nothing from it, then
// begins its own read of pid 3 and keeps the [own] it gives, and the first alone keeps [shared]. The
// bound is 0, not a nanosecond: Windows' clock moves at its timer's tick,
// so a nanosecond may not have passed when the second listing meets the read.
//
// What it costs when this fails: two listings side by side each begin a read of the same process; or
// a listing keeps arguments read more than a second before it began, which a pid's new process takes.
func TestCmdlinesContextJoinsAReadAnotherListingWaitsOnWithinItsBoundAlone(t *testing.T) {
	t.Parallel()
	for _, bound := range []time.Duration{time.Hour, 0} {
		g := &readGate{bound: bound, max: cmdlineReadsMax}
		held := make(chan struct{})
		free := sync.OnceFunc(func() { close(held) })
		t.Cleanup(func() { free(); g.ended.Wait() })
		begun := make(chan struct{})
		var reads atomic.Int32
		start := func(pid int) func() ([]string, bool) {
			if pid == 4 {
				return func() ([]string, bool) { free(); return []string{"p4"}, true }
			}
			if reads.Add(1) > 1 {
				return func() ([]string, bool) { return []string{"own"}, true }
			}
			return func() ([]string, bool) { close(begun); <-held; return []string{"shared"}, true }
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		t.Cleanup(cancel)
		var first []Cmdline
		var firstErr error
		var wg sync.WaitGroup
		wg.Go(func() { first, firstErr = listCmdlines(ctx, g, []int{3}, start) })
		<-begun
		second, err := listCmdlines(ctx, g, []int{4, 3}, start)
		wg.Wait()
		if firstErr != nil || len(first) != 1 || !slices.Equal(first[0].Argv, []string{"shared"}) {
			t.Errorf("bound %v: the listing whose read of pid 3 a second joined kept %v with %v; want pid 3, [shared], and no error", bound, first, firstErr)
		}
		switch {
		case bound == time.Hour && (reads.Load() != 1 || err != nil || !slices.Equal(cmdlinePids(second), []int{3, 4}) || !slices.Equal(second[0].Argv, []string{"shared"})):
			t.Errorf("bound %v: a listing that joined pid 3's read within its bound kept %v with %v, %d reads of pid 3 begun; want 3, [shared], and 4, no error, and 1", bound, second, err, reads.Load())
		case bound == 0 && (reads.Load() != 2 || err != nil || !slices.Equal(cmdlinePids(second), []int{3, 4}) || !slices.Equal(second[0].Argv, []string{"own"})):
			t.Errorf("bound %v: a listing beside pid 3's read past its bound kept %v with %v, %d reads of pid 3 begun; want 3, [own], and 4, no error, and 2", bound, second, err, reads.Load())
		}
	}
}

// TestCmdlinesContextLeavesAStalledReadUnreadAtItsDeadlineAndHoldsNoOtherPid: with a deadline two
// seconds away and a bound of an hour, a listing whose read of pid 3 stalls, and whose read of pid 2
// waits until pid 4's read has begun, keeps pids 1, 2, 4 and 5 and names pid 3 unread, in an error
// that matches ErrCmdlinesUnread and context.DeadlineExceeded, and not context.Canceled.
//
// What it costs when this fails: a read waits on the one before it, so one stalled process leaves
// each process after it unread, every live one, and a caller takes the listing's end for theirs; or
// the caller can't tell a listing its deadline ended from one cut short for any other cause.
func TestCmdlinesContextLeavesAStalledReadUnreadAtItsDeadlineAndHoldsNoOtherPid(t *testing.T) {
	t.Parallel()
	g := &readGate{bound: time.Hour, max: cmdlineReadsMax}
	release := make(chan struct{})
	t.Cleanup(func() { close(release); g.ended.Wait() })
	fourBegun := make(chan struct{})
	start := func(pid int) func() ([]string, bool) {
		switch pid {
		case 2:
			return func() ([]string, bool) {
				select {
				case <-fourBegun:
					return []string{"p2"}, true
				case <-release:
					return nil, false
				}
			}
		case 3:
			return stalled(release, g.bound, []string{"stalled"})
		case 4:
			return func() ([]string, bool) { close(fourBegun); return []string{"p4"}, true }
		default:
			return at(pid)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	list, err := listCmdlines(ctx, g, []int{5, 4, 3, 2, 1}, start)
	if got := cmdlinePids(list); !slices.Equal(got, []int{1, 2, 4, 5}) {
		t.Errorf("a listing to its deadline beside a stalled pid 3, pid 2's read waiting on pid 4's, kept pids %v; want 1, 2, 4 and 5", got)
	}
	if pids, ok := unreadOf(err); !ok || !slices.Equal(pids, []int{3}) || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		t.Errorf("a listing to its deadline beside a stalled pid 3 gave %v; want ErrCmdlinesUnread naming pid 3 alone, matching context.DeadlineExceeded and not context.Canceled", err)
	}
}

// TestCmdlinesContextCancelEndsTheListingAtOnce: with no deadline and a bound of an hour, a listing
// whose read of pid 3 stalls returns once its context is cancelled, with pid 3 unread, in an error
// that matches ErrCmdlinesUnread and context.Canceled, and not context.DeadlineExceeded.
//
// What it costs when this fails: a caller that gives up on a listing, as one shutting down does, is
// held until every stalled read ends or the bound passes.
func TestCmdlinesContextCancelEndsTheListingAtOnce(t *testing.T) {
	t.Parallel()
	g := &readGate{bound: time.Hour, max: cmdlineReadsMax}
	release := make(chan struct{})
	t.Cleanup(func() { close(release); g.ended.Wait() })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	start := func(int) func() ([]string, bool) {
		read := stalled(release, g.bound, []string{"stalled"})
		return func() ([]string, bool) { cancel(); return read() }
	}
	list, err := listCmdlines(ctx, g, []int{3}, start)
	if pids, ok := unreadOf(err); !ok || !slices.Equal(pids, []int{3}) || len(list) != 0 || !errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a listing cancelled while its read of pid 3 stalls kept %v with %v; want none, pid 3 unread, matching context.Canceled and not context.DeadlineExceeded", cmdlinePids(list), err)
	}
}

// TestCmdlinesContextWithNoDeadlineKeepsTheOneSecondBound: Cmdlines' gate is bound at a second, and
// a listing whose context has none, never cancelled, whose read of pid 1 stalls for ten seconds,
// returns pid 2 with pid 1 unread, in an error that matches neither context's error.
//
// What it costs when this fails: a caller that hands a context with no deadline, as
// context.Background is, waits for as long as a stalled read is held, with no end.
func TestCmdlinesContextWithNoDeadlineKeepsTheOneSecondBound(t *testing.T) {
	t.Parallel()
	if cmdlineReads.bound != time.Second {
		t.Errorf("Cmdlines' gate is bound at %v; want 1s", cmdlineReads.bound)
	}
	g := &readGate{bound: cmdlineReadBound, max: cmdlineReadsMax}
	release := make(chan struct{})
	t.Cleanup(func() { close(release); g.ended.Wait() })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	start := func(pid int) func() ([]string, bool) {
		if pid == 1 {
			return stalled(release, g.bound, []string{"stalled"})
		}
		return at(pid)
	}
	list, err := listCmdlines(ctx, g, []int{1, 2}, start)
	if pids, ok := unreadOf(err); !ok || !slices.Equal(pids, []int{1}) || !slices.Equal(cmdlinePids(list), []int{2}) || ctxErrOf(err) {
		t.Errorf("a listing with no deadline beside a stalled pid 1 kept %v with %v; want pid 2, with pid 1 unread and no context's error", cmdlinePids(list), err)
	}
}

// TestCmdlinesContextAlreadyEndedBeginsNoRead: a listing whose context was cancelled, or whose
// deadline has passed, before it is called begins no read, and is no list and that context's error.
//
// What it costs when this fails: a caller that has given up still begins a read of every process,
// each of which may stall in the kernel and hold a goroutine past the call.
func TestCmdlinesContextAlreadyEndedBeginsNoRead(t *testing.T) {
	t.Parallel()
	g := &readGate{bound: cmdlineReadBound, max: cmdlineReadsMax}
	t.Cleanup(g.ended.Wait)
	var begun atomic.Int32
	start := func(pid int) func() ([]string, bool) {
		begun.Add(1)
		return at(pid)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	past, cancelPast := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelPast()
	for _, c := range []struct {
		name string
		ctx  context.Context
		want error
	}{
		{"cancelled", cancelled, context.Canceled},
		{"past its deadline", past, context.DeadlineExceeded},
	} {
		list, err := listCmdlines(c.ctx, g, []int{1, 2}, start)
		if list != nil || !errors.Is(err, c.want) || errors.Is(err, ErrCmdlinesUnread) {
			t.Errorf("a listing whose context was %s before the call kept %v with %v; want no list and %v alone", c.name, list, err, c.want)
		}
	}
	if n := begun.Load(); n != 0 {
		t.Errorf("listings whose context had ended before the call began %d reads; want none", n)
	}
}
