package keep

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// every and again are the fake's Every and Again, in a bubble's time.
const (
	every = 10 * time.Second
	again = 3 * time.Second
)

// event is one start or end of a fake child, in the order they came.
type event struct {
	start bool
	key   string
	value int
	grace time.Duration
	at    time.Time
	err   error // an end's
}

// fake is a Set's list, read by a script, and the runs of its children, held in a synctest bubble:
// a run holds until its context ends, or with exit, returns at once as an exit with code 1; a run of
// a key in runsOn returns at once as proc's WhyUnkillable, its program left running.
type fake struct {
	lists  [][]Item[int] // read i gives lists[min(i, len-1)]
	fail   map[int]error // read i's error, in place of its list
	panic  map[int]bool  // read i panics
	exit   bool
	runsOn map[string]bool
	holds  func(proc.Cmd) (proc.PeakKind, error)

	readc chan int // each read's index, as it is read

	mu       sync.Mutex
	reads    int
	readAt   []time.Time
	events   []event
	listErrs []error
}

// newFake is a fake that reads lists, in order, the last again and again.
func newFake(lists ...[]Item[int]) *fake {
	return &fake{lists: lists, fail: map[int]error{}, panic: map[int]bool{}, readc: make(chan int, 1000)}
}

// set is the fake's Set, with every and again, Cmd giving a command that names the item.
func (f *fake) set() Set[int] {
	return Set[int]{
		Items: f.items, Every: every, Again: again,
		Cmd: func(it Item[int]) proc.Cmd {
			return proc.Cmd{Path: "/fake", Args: []string{it.Key, strconv.Itoa(it.Value)}, Timeout: time.Hour, MaxOutput: 1}
		},
		Ended: func(key string, err error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.events = append(f.events, event{key: key, err: err, at: time.Now()})
		},
		ListError: func(err error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.listErrs = append(f.listErrs, err)
		},
	}
}

// items is the Set's Items: the script's read.
func (f *fake) items() ([]Item[int], error) {
	f.mu.Lock()
	i := f.reads
	f.reads++
	f.readAt = append(f.readAt, time.Now())
	f.mu.Unlock()
	f.readc <- i
	switch {
	case f.panic[i]:
		panic(fmt.Sprintf("read %d panics", i))
	case f.fail[i] != nil:
		return nil, f.fail[i]
	}
	return f.lists[min(i, len(f.lists)-1)], nil
}

// run is the fake proc.Run.
func (f *fake) run(ctx context.Context, c proc.Cmd) (proc.Result, error) {
	value, _ := strconv.Atoi(c.Args[1])
	f.mu.Lock()
	f.events = append(f.events, event{start: true, key: c.Args[0], value: value, grace: c.Grace, at: time.Now()})
	f.mu.Unlock()
	if f.exit {
		return proc.Result{Code: 1, End: proc.EndExited}, nil
	}
	if f.runsOn[c.Args[0]] {
		return proc.Result{Code: -1}, errors.Join(proc.Ended{Why: proc.WhyUnkillable})
	}
	<-ctx.Done()
	return proc.Result{Code: -1}, errors.Join(proc.Ended{Why: proc.WhyCancelled}, context.Cause(ctx))
}

// keep runs keep with the fake in the bubble until stop is called, which ends its ctx and gives
// what keep returned.
func (f *fake) keep(t *testing.T, s Set[int]) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	holds := f.holds
	if holds == nil {
		holds = func(proc.Cmd) (proc.PeakKind, error) { return proc.PeakNone, nil }
	}
	go func() { done <- keep(ctx, s, f.run, holds) }()
	return func() error {
		cancel()
		return <-done
	}
}

// waitRead waits, the bubble's clock running, for read n to be read, and then for every goroutine
// of the bubble to block, its list matched.
func (f *fake) waitRead(n int) {
	for i := range f.readc {
		if i == n {
			break
		}
	}
	synctest.Wait()
}

// log is the events so far.
func (f *fake) log() []event {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]event(nil), f.events...)
}

// of is the events of key, starts or ends.
func of(events []event, key string, start bool) []event {
	var out []event
	for _, e := range events {
		if e.key == key && e.start == start {
			out = append(out, e)
		}
	}
	return out
}

// cancelledBy is whether err is a run's end by its context with cause.
func cancelledBy(err, cause error) bool {
	var e proc.Ended
	return errors.As(err, &e) && e.Why == proc.WhyCancelled && errors.Is(err, cause)
}

// TestASetKeepCannotKeepIsRefusedBeforeAnyChildStarts: a Set with Every 0 or below, Again below
// zero, or no Items or no Cmd is refused by Keep with its own error, and Items and Cmd are never called.
//
// What it costs when this fails: a Set whose Every is 0 reads its list in a loop that never
// pauses, and one with no Cmd panics in a child, both long after the call that should have said so.
func TestASetKeepCannotKeepIsRefusedBeforeAnyChildStarts(t *testing.T) {
	t.Parallel()
	called := 0
	good := Set[int]{
		Items: func() ([]Item[int], error) { called++; return []Item[int]{{Key: "a"}}, nil },
		Every: time.Second,
		Cmd:   func(Item[int]) proc.Cmd { called++; return proc.Cmd{} },
	}
	for _, r := range []struct {
		name string
		set  func(*Set[int])
		want error
	}{
		{"Every 0", func(s *Set[int]) { s.Every = 0 }, errEvery},
		{"Every below zero", func(s *Set[int]) { s.Every = -time.Second }, errEvery},
		{"Again below zero", func(s *Set[int]) { s.Again = -1 }, errAgain},
		{"no Items", func(s *Set[int]) { s.Items = nil }, errItems},
		{"no Cmd", func(s *Set[int]) { s.Cmd = nil }, errCmd},
	} {
		s := good
		r.set(&s)
		if err := Keep(t.Context(), s); !errors.Is(err, r.want) {
			t.Errorf("%s: Keep gave %v, want %v", r.name, err, r.want)
		}
	}
	if called != 0 {
		t.Errorf("Items and Cmd were called %d times by refused Sets, want none", called)
	}
}

// TestARemovedItemsChildIsEndedWithinOneEvery: of a list of a and b, read again one Every later
// as a alone, b's child is ended at that read, before the clock moves on: Ended is given its end,
// which matches ErrLeft and proc's WhyCancelled. a's child is not ended, and nothing is started.
//
// What it costs when this fails: a removed item's program runs on, holding what it holds, until a
// later read, or until the process that keeps it ends.
func TestARemovedItemsChildIsEndedWithinOneEvery(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := newFake([]Item[int]{{Key: "a"}, {Key: "b"}}, []Item[int]{{Key: "a"}})
		stop := f.keep(t, f.set())
		f.waitRead(0)
		if n := len(f.log()); n != 2 {
			t.Fatalf("after the first read: %d events, want a and b started", n)
		}
		f.waitRead(1)
		events := f.log()
		f.mu.Lock()
		gap := f.readAt[1].Sub(f.readAt[0])
		f.mu.Unlock()
		if gap != every {
			t.Errorf("the second read came %v after the first, want one Every, %v", gap, every)
		}
		if ends := of(events, "b", false); len(ends) != 1 || !errors.Is(ends[0].err, ErrLeft) || !cancelledBy(ends[0].err, ErrLeft) {
			t.Errorf("b's ends at the read that dropped it: %v, want one, matching ErrLeft and WhyCancelled", ends)
		}
		if len(of(events, "a", false)) != 0 || len(of(events, "a", true)) != 1 || len(of(events, "b", true)) != 1 {
			t.Errorf("events %v, want a and b each started once, and a not ended", events)
		}
		if err := stop(); err != nil {
			t.Errorf("Keep gave %v at its ctx's end, want nil", err)
		}
	})
}

// TestAnEndedChildOfAListedItemRunsAgainAfterAgainAndNotBefore: a child whose program exits at
// once is started again exactly Again after each end, at 0, 3, 6 and 9 seconds with Every 10s
// and Again 3s, each end given to Ended as Exited with code 1. Once the read at 10s drops its
// item, during a pause, it is not started again at 12s, nor by the read at 20s.
//
// What it costs when this fails: a program that fails at its start is run again in a loop with no
// pause, or waits longer than it was told; or a removed item's program comes back after its pause.
func TestAnEndedChildOfAListedItemRunsAgainAfterAgainAndNotBefore(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := newFake([]Item[int]{{Key: "a"}}, []Item[int]{})
		f.exit = true
		stop := f.keep(t, f.set())
		f.waitRead(1)
		f.waitRead(2)
		events := f.log()
		starts, ends := of(events, "a", true), of(events, "a", false)
		if len(starts) != 4 || len(ends) != 4 {
			t.Fatalf("a started %d times and ended %d, want 4 and 4 in the 10s it was listed: %v", len(starts), len(ends), events)
		}
		for i := 1; i < len(starts); i++ {
			if gap := starts[i].at.Sub(ends[i-1].at); gap != again {
				t.Errorf("start %d came %v after the end before it, want Again, %v", i, gap, again)
			}
		}
		for _, e := range ends {
			if x, ok := errors.AsType[Exited](e.err); !ok || x.Code != 1 {
				t.Errorf("an end of a: %v, want Exited with code 1", e.err)
			}
		}
		if err := stop(); err != nil {
			t.Errorf("Keep gave %v at its ctx's end, want nil", err)
		}
	})
}

// TestAListErrorEndsNothing: with a and b running, a read that fails, one whose Items panics and
// one that names a key twice, c among them, end nothing and start nothing: not c, and not a again.
// ListError is given each, matching ErrList, the failing one its cause, the panicking one
// ErrPanicked; the read after them, of a and b, changes nothing.
//
// What it costs when this fails: a list that cannot be read for a moment, a file half written or a
// database away, ends every program kept, or a list of two of one key runs both.
func TestAListErrorEndsNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ab := []Item[int]{{Key: "a"}, {Key: "b"}}
		f := newFake(ab, nil, nil, []Item[int]{{Key: "a"}, {Key: "c"}, {Key: "b"}, {Key: "c", Value: 1}}, ab)
		cause := errors.New("the list's file is half written")
		f.fail[1], f.panic[2] = cause, true
		stop := f.keep(t, f.set())
		f.waitRead(4)
		if events := f.log(); len(events) != 2 || len(of(events, "a", true)) != 1 || len(of(events, "b", true)) != 1 {
			t.Errorf("events over the three list errors: %v, want a and b started once and nothing else", events)
		}
		f.mu.Lock()
		errs := append([]error(nil), f.listErrs...)
		f.mu.Unlock()
		if len(errs) != 3 {
			t.Fatalf("ListError was given %v, want the three", errs)
		}
		for i, want := range []error{cause, ErrPanicked, ErrList} {
			if !errors.Is(errs[i], ErrList) || !errors.Is(errs[i], want) {
				t.Errorf("list error %d: %v, want ErrList and %v", i, errs[i], want)
			}
		}
		if err := stop(); err != nil {
			t.Errorf("Keep gave %v at its ctx's end, want nil", err)
		}
	})
}

// TestAChangedValueRestartsOnlyThatChild: of a and b at 1, read again with a at 2, a's child is
// ended, its end matching ErrChanged, and then started at 2, after that end; b's is neither ended
// nor started again.
//
// What it costs when this fails: a changed setting is never taken up, or every program kept is
// restarted for one item's change, or the new program starts while the old one still holds its port.
func TestAChangedValueRestartsOnlyThatChild(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := newFake([]Item[int]{{Key: "a", Value: 1}, {Key: "b", Value: 1}}, []Item[int]{{Key: "a", Value: 2}, {Key: "b", Value: 1}})
		stop := f.keep(t, f.set())
		f.waitRead(1)
		events := f.log()
		if b := of(events, "b", true); len(b) != 1 || len(of(events, "b", false)) != 0 {
			t.Errorf("b over a's change: %v, want started once and not ended", events)
		}
		var a []event
		for _, e := range events {
			if e.key == "a" {
				a = append(a, e)
			}
		}
		if len(a) != 3 || !a[0].start || a[0].value != 1 || a[1].start || !cancelledBy(a[1].err, ErrChanged) || !a[2].start || a[2].value != 2 {
			t.Errorf("a's events: %v, want started at 1, ended matching ErrChanged, then started at 2", a)
		}
		if err := stop(); err != nil {
			t.Errorf("Keep gave %v at its ctx's end, want nil", err)
		}
	})
}

// TestAPanicInCmdEndsOnlyThatStart: a Cmd that panics for a's first start ends that start alone,
// given to Ended as ErrPanicked; a is started again Again later, and b, started beside it, is not
// ended. An Ended that panics at each call is dropped, and keep goes on.
//
// What it costs when this fails: one item's bad value takes down the process that keeps every
// program, or a's child is never tried again.
func TestAPanicInCmdEndsOnlyThatStart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := newFake([]Item[int]{{Key: "a"}, {Key: "b"}})
		s := f.set()
		cmd, panicked := s.Cmd, false
		s.Cmd = func(it Item[int]) proc.Cmd {
			if it.Key == "a" && !panicked {
				panicked = true
				panic("a's first Cmd")
			}
			return cmd(it)
		}
		ended := s.Ended
		s.Ended = func(key string, err error) {
			ended(key, err)
			panic("Ended panics")
		}
		stop := f.keep(t, s)
		f.waitRead(1)
		events := f.log()
		aEnds, aStarts := of(events, "a", false), of(events, "a", true)
		if len(aEnds) != 1 || !errors.Is(aEnds[0].err, ErrPanicked) || len(aStarts) != 1 || aStarts[0].at.Sub(aEnds[0].at) != again {
			t.Errorf("a's events: %v, want an end by ErrPanicked, then a start Again later", events)
		}
		if len(of(events, "b", true)) != 1 || len(of(events, "b", false)) != 0 {
			t.Errorf("b's events: %v, want started once and not ended", events)
		}
		if err := stop(); err != nil {
			t.Errorf("Keep gave %v at its ctx's end, want nil", err)
		}
	})
}

// TestAGraceProcDoesNotHoldIsRunAsGraceZero: where Holds refuses a Cmd's Grace with
// proc.ErrNoGrace, the child is run with Grace 0; where it gives another refusal of what the
// system cannot hold, the child is not run, Ended is given that refusal, and Holds is asked again
// Again later.
//
// What it costs when this fails: on Windows every child with a Grace and no Terminal is refused,
// and never runs; or a refusal that is no Grace's is run past.
func TestAGraceProcDoesNotHoldIsRunAsGraceZero(t *testing.T) {
	t.Parallel()
	notHeld := fmt.Errorf("planted: %w", proc.ErrNotHeld)
	for _, r := range []struct {
		name    string
		refusal error
		grace   bool // the refusal is the Grace's alone
	}{
		{"ErrNoGrace", proc.ErrNoGrace, true},
		{"another ErrNotHeld", notHeld, false},
	} {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				f := newFake([]Item[int]{{Key: "a"}})
				var mu sync.Mutex
				var asked []time.Time
				f.holds = func(c proc.Cmd) (proc.PeakKind, error) {
					mu.Lock()
					defer mu.Unlock()
					asked = append(asked, time.Now())
					if c.Grace > 0 || !r.grace {
						return proc.PeakNone, r.refusal
					}
					return proc.PeakNone, nil
				}
				s := f.set()
				cmd := s.Cmd
				s.Cmd = func(it Item[int]) proc.Cmd {
					c := cmd(it)
					c.Grace = time.Hour
					return c
				}
				stop := f.keep(t, s)
				f.waitRead(0)
				events := f.log()
				if r.grace {
					if starts := of(events, "a", true); len(events) != 1 || len(starts) != 1 || starts[0].grace != 0 {
						t.Errorf("a Cmd whose Grace is refused with ErrNoGrace: %v, want it run once, with Grace 0", events)
					}
				} else {
					if ends := of(events, "a", false); len(events) != 1 || len(ends) != 1 || !errors.Is(ends[0].err, notHeld) {
						t.Errorf("a Cmd refused with another ErrNotHeld: %v, want it not run, and the refusal given to Ended", events)
					}
					f.waitRead(1)
					mu.Lock()
					if len(asked) < 2 || asked[1].Sub(asked[0]) != again {
						t.Errorf("Holds asked at %v, want again Again after the first", asked)
					}
					mu.Unlock()
				}
				if err := stop(); err != nil {
					t.Errorf("Keep gave %v at its ctx's end, want nil", err)
				}
			})
		})
	}
}

// deathBy is a program's end as proc.Run gives it in its error, with code; a death by a signal
// has a code below 0.
type deathBy int

func (deathBy) Error() string   { return "planted: a program's end" }
func (d deathBy) ExitCode() int { return int(d) }

// TestADeathBySignalAloneIsExited: a run that proc.Run ended with End EndSignal and an error that
// is that death alone is the program's own end, Exited; the same death joined with any other
// fault of the run, an error with a code of 0 or above, or an End not EndSignal is not.
//
// What it costs when this fails: a program killed from outside is reported as a failure of its
// run, not as its end; or a fault of the run, joined to a death, is hidden as the program's end.
func TestADeathBySignalAloneIsExited(t *testing.T) {
	t.Parallel()
	fault := errors.New("planted: a fault of the run")
	for _, r := range []struct {
		name string
		end  proc.EndKind
		err  error
		want bool
	}{
		{"a death by a signal, joined alone", proc.EndSignal, errors.Join(deathBy(-1)), true},
		{"a death by a signal, as it is", proc.EndSignal, deathBy(-1), true},
		{"a death joined with a fault", proc.EndSignal, errors.Join(deathBy(-1), fault), false},
		{"a fault alone", proc.EndSignal, errors.Join(fault), false},
		{"a fault wrapping a death", proc.EndSignal, errors.Join(fmt.Errorf("the Stdout writer: %w", deathBy(-1))), false},
		{"a code of 0 or above", proc.EndSignal, errors.Join(deathBy(2)), false},
		{"an End not EndSignal", proc.EndNone, errors.Join(deathBy(-1)), false},
	} {
		if got := killedAlone(proc.Result{Code: -1, End: r.end}, r.err); got != r.want {
			t.Errorf("%s: killedAlone %v, want %v", r.name, got, r.want)
		}
	}
}

// TestAValueThatCannotBeComparedIsAListThatCannotBeRead: a Set[any] whose list holds a slice as
// b's value is a list that cannot be read, at each read: ListError is given it, matching ErrList,
// no child starts, a's included, and Keep returns nil at its ctx's end, with no panic.
//
// What it costs when this fails: the second read of such a list panics in Keep, comparing b's value
// with the one its child runs from, and every child kept beside it is ended with the panic.
func TestAValueThatCannotBeComparedIsAListThatCannotBeRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var starts []string
		var listErrs []error
		readc, reads := make(chan int, 100), 0
		s := Set[any]{
			Items: func() ([]Item[any], error) {
				readc <- reads
				reads++
				return []Item[any]{{Key: "a", Value: 1}, {Key: "b", Value: []int{1}}}, nil
			},
			Every: every, Again: again,
			Cmd: func(it Item[any]) proc.Cmd {
				return proc.Cmd{Path: "/fake", Args: []string{it.Key}, Timeout: time.Hour, MaxOutput: 1}
			},
			ListError: func(err error) {
				mu.Lock()
				defer mu.Unlock()
				listErrs = append(listErrs, err)
			},
		}
		run := func(ctx context.Context, c proc.Cmd) (proc.Result, error) {
			mu.Lock()
			starts = append(starts, c.Args[0])
			mu.Unlock()
			<-ctx.Done()
			return proc.Result{Code: -1}, errors.Join(proc.Ended{Why: proc.WhyCancelled}, context.Cause(ctx))
		}
		holds := func(proc.Cmd) (proc.PeakKind, error) { return proc.PeakNone, nil }
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan any, 1)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					done <- r
				}
			}()
			done <- keep(ctx, s, run, holds)
		}()
		for i := range readc {
			if i == 1 {
				break
			}
		}
		synctest.Wait()
		cancel()
		if got := <-done; got != nil {
			t.Errorf("Keep over a list with a slice as b's value: %v, want nil", got)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(starts) != 0 {
			t.Errorf("starts over that list: %v, want none", starts)
		}
		if len(listErrs) != 2 || !errors.Is(listErrs[0], ErrList) || !errors.Is(listErrs[1], ErrList) {
			t.Errorf("ListError was given %v, want two errors, one for each read, matching ErrList", listErrs)
		}
	})
}

// TestAProgramProcLeftRunningHoldsItsKey: a's run ends with proc's WhyUnkillable, its program left
// running, at its first start; a is not started again, not Again later and not for its value's
// change at the next read, and its one end, given to Ended, matches ErrRunsOn and WhyUnkillable.
// b, beside it, is started once and not ended, and Keep's return at its ctx's end matches ErrRunsOn
// and names a.
//
// What it costs when this fails: a program no signal reaches is joined by another copy of itself
// each Again, or beside it at its value's change, and Keep returns nil with it still running.
func TestAProgramProcLeftRunningHoldsItsKey(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f := newFake([]Item[int]{{Key: "a", Value: 1}, {Key: "b", Value: 1}}, []Item[int]{{Key: "a", Value: 2}, {Key: "b", Value: 1}})
		f.runsOn = map[string]bool{"a": true}
		stop := f.keep(t, f.set())
		f.waitRead(2)
		events := f.log()
		aStarts, aEnds := of(events, "a", true), of(events, "a", false)
		if len(aStarts) != 1 || aStarts[0].value != 1 {
			t.Errorf("a's starts: %v, want one, at 1, and none after its program was left running", aStarts)
		}
		var e proc.Ended
		if len(aEnds) != 1 || !errors.Is(aEnds[0].err, ErrRunsOn) || !errors.As(aEnds[0].err, &e) || e.Why != proc.WhyUnkillable {
			t.Errorf("a's ends: %v, want one, matching ErrRunsOn and WhyUnkillable", aEnds)
		}
		if len(of(events, "b", true)) != 1 || len(of(events, "b", false)) != 0 {
			t.Errorf("b's events: %v, want started once and not ended", events)
		}
		if err := stop(); !errors.Is(err, ErrRunsOn) || !strings.Contains(err.Error(), `"a"`) {
			t.Errorf("Keep gave %v at its ctx's end, want an error matching ErrRunsOn that names a", err)
		}
	})
}
