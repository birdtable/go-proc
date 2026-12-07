// Package keep keeps one child process running for each item of a list, and reads the list again
// and again: a child is started for each item listed, ended when its item leaves the list or its
// value changes, and run again, a pause after it ended, while its item is still listed.
//
// Each child is one proc.Run under a context of its own, and keep ends a child only by cancelling
// that context: the stop signal, the Cmd's Grace and the kill of the child's whole tree are proc's.
// Where proc holds no Grace for the Cmd, proc.Holds refusing it with proc.ErrNoGrace, keep runs the
// Cmd with Grace 0, so the child is ended at once, with no signal it can catch. That is one rule
// for every system, read from proc, never from the system's name: on Windows, where proc holds a
// Grace only for a run with Terminal from a process with a console, a child without Terminal is
// ended at once; on Linux and macOS every child is sent the stop signal and killed after its Grace.
//
// keep holds these:
//   - A list that cannot be read leaves the running children as they are: Items' error, a panic in
//     Items, a list that names a key twice, and one with a value == cannot compare end nothing and
//     start nothing.
//   - One child's crash, panic or kill ends no other: each runs, ends and runs again on its own,
//     and a panic in Cmd ends only that item's attempt.
//   - An item that leaves the list has its child ended, at the read that no longer lists it.
//   - When ctx ends, Keep ends every child and waits for each to end before it returns.
//   - A child whose program proc could not end, its tree out of reach of any signal (proc's
//     WhyUnkillable), holds its key: no child of that key starts again while Keep runs, and Keep's
//     return names the key, matching ErrRunsOn.
//
// keep reports through the Set's own funcs, Ended for each end of a child and ListError for each
// list that could not be read, and writes nothing itself: a child's output goes where its Cmd says.
package keep

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// Item is one item of the list: Key names it, and is the child's while it is listed, and Value is
// what the child is run from. A Value that changes while its Key is listed ends the child and runs
// it again from the new one.
type Item[V comparable] struct {
	Key   string
	Value V
}

// Set is what Keep keeps running. Its Ended and ListError are called one at a time, never at once,
// so one that takes its time holds up the other's calls and every child's next start; a panic in
// either is recovered and dropped.
type Set[V comparable] struct {
	// Items reads the list, at Keep's start and then every Every. An error, a panic, a list that
	// names a key twice, or one with a value == cannot compare (a V of interface type, or holding
	// one, whose value holds a slice, map or func) is a list that cannot be read: it ends nothing and
	// starts nothing, and is given to ListError. Items is called from one goroutine at a time.
	Items func() ([]Item[V], error)
	// Every is the time between two reads of the list, above zero.
	Every time.Duration
	// Again is the pause between a child's end and its next start, while its item is still listed
	// as of the last read of the list; not below zero, and 0 runs it again at once.
	Again time.Duration
	// Cmd gives the command each start of an item's child runs, its output writers included. It is
	// called once for each start. A panic in it ends that start alone, given to Ended, and the
	// child is run again after Again. Each start is one proc.Run: it is ended at the Cmd's Timeout,
	// and once it has written MaxOutput bytes to one stream, a Stdout or Stderr writer or not, as
	// proc keeps and counts each byte; so a child that writes without end is ended at MaxOutput and
	// run again, and holds up to MaxOutput bytes of each stream while it runs.
	Cmd func(Item[V]) proc.Cmd
	// Ended, when not nil, is given each end of a child, with its item's key and why it ended,
	// never nil: Exited for the program's own exit, whatever its code; proc.Run's error for a run
	// that proc refused or ended, which matches ErrLeft or ErrChanged for a child keep ended for
	// its item, and Keep's ctx's cause for one ended at Keep's end; or the panic of Cmd. It is
	// called once the child's tree has ended and before the child is run again; but for a tree proc
	// could not end, whose error matches ErrRunsOn and proc's WhyUnkillable, and whose key is held.
	Ended func(key string, err error)
	// ListError, when not nil, is given the error of each list that could not be read, which
	// matches ErrList.
	ListError func(err error)
}

// ErrLeft is the cause of the end of a child whose item left the list: proc.Run's error, which
// Ended is given, matches it.
var ErrLeft = errors.New("keep: its item left the list")

// ErrChanged is the cause of the end of a child whose item's value changed: proc.Run's error,
// which Ended is given, matches it.
var ErrChanged = errors.New("keep: its item's value changed")

// ErrList is matched by each error ListError is given: Items' error, which it wraps, a panic in
// Items, a list that names a key twice, or one with a value == cannot compare.
var ErrList = errors.New("keep: the list could not be read")

// ErrRunsOn is matched by the end of a child whose program proc left running, its tree out of reach
// of any signal (proc's WhyUnkillable), which Ended is given, and by Keep's return when it ends with
// such a program running: the child's key is held, and no child of it starts again while Keep runs,
// as keep cannot tell when that program ends.
var ErrRunsOn = errors.New("keep: a child's program runs on, out of proc's reach, and its key is held")

// ErrPanicked is matched by the error of a start whose Cmd panicked, which Ended is given, and by
// the ListError of an Items that panicked.
var ErrPanicked = errors.New("keep: a func of the Set panicked")

// What keep wraps: each exported error as built, so a value a caller stores in one later, nil
// included, changes what a match finds and never what keep ends or reports.
var (
	errLeft     = fmt.Errorf("%w", ErrLeft)
	errChanged  = fmt.Errorf("%w", ErrChanged)
	errList     = fmt.Errorf("%w", ErrList)
	errPanicked = fmt.Errorf("%w", ErrPanicked)
	errRunsOn   = fmt.Errorf("%w", ErrRunsOn)
)

// errUnkillable is proc's end of a run whose tree no signal reached: its program runs on.
var errUnkillable = proc.Ended{Why: proc.WhyUnkillable}

// The refusals of a Set, by Keep, before any child starts.
var (
	errEvery = errors.New("keep: the Set's Every is not above zero")
	errAgain = errors.New("keep: the Set's Again is below zero")
	errItems = errors.New("keep: the Set has no Items")
	errCmd   = errors.New("keep: the Set has no Cmd")
)

// Exited is the end of a child by its program's own exit, whatever its code: what Ended is given
// when proc.Run returned no error, or when its one error is the program's death by a signal
// go-proc did not send (End proc.EndSignal), which proc.Run gives as an error. Its fields are the
// run's proc.Result's.
type Exited struct {
	// Code is the program's exit code, -1 when it was ended by a signal.
	Code int
	// End is how the program ended, as far as its system can tell.
	End proc.EndKind
	// Signal is the signal when End is proc.EndSignal, and nil otherwise.
	Signal os.Signal
	// Status is the NTSTATUS value when End is proc.EndAbnormal, and 0 otherwise.
	Status uint32
}

// Error says how the program ended.
func (e Exited) Error() string {
	if e.End == proc.EndSignal {
		return fmt.Sprintf("keep: the program was ended by signal %v", e.Signal)
	}
	if e.End == proc.EndAbnormal {
		return fmt.Sprintf("keep: the program ended abnormally, status %#x", e.Status)
	}
	return fmt.Sprintf("keep: the program exited with code %d", e.Code)
}

// Keep keeps s's children running until ctx ends, then ends each, waits for each to end, and
// returns nil; or, when a program proc could not end runs on, an error naming each such key that
// matches ErrRunsOn. A Set with Every not above zero, Again below zero, or no Items or Cmd is refused
// with an error before the list is read and before any child starts.
//
// The list is read at once and then every Every. After a read, the children whose items left the
// list or changed value are ended, all at once, and Keep waits for each of them to end, which
// takes at most its Grace and proc's drain, and then its Cmd's writers' last Write, which proc
// waits on with no bound: a blocked writer of a child keep ends holds every later read. Then a
// child is started for each key that has none, in the list's order, but for a key that is held
// (ErrRunsOn). So a key's child of an old value has ended before its new one starts.
func Keep[V comparable](ctx context.Context, s Set[V]) error {
	return keep(ctx, s, proc.Run, proc.Holds)
}

// runFunc is proc.Run, or a test's own.
type runFunc func(context.Context, proc.Cmd) (proc.Result, error)

// holdsFunc is proc.Holds, or a test's own.
type holdsFunc func(proc.Cmd) (proc.PeakKind, error)

// keep is Keep, with the run and the Holds its children use given.
func keep[V comparable](ctx context.Context, s Set[V], run runFunc, holds holdsFunc) (err error) {
	if err := check(s); err != nil {
		return err
	}
	k := &keeper[V]{set: s, run: run, holds: holds, kids: map[string]*child[V]{}, held: map[string]error{}}
	defer func() { err = k.endAll() }()
	tick := time.NewTicker(s.Every)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			return nil
		}
		items, err := k.read()
		if err != nil {
			k.say.list(s.ListError, err)
		} else {
			k.match(ctx, items)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// check is the refusal of a Set Keep cannot keep, or nil.
func check[V comparable](s Set[V]) error {
	switch {
	case s.Every <= 0:
		return errEvery
	case s.Again < 0:
		return errAgain
	case s.Items == nil:
		return errItems
	case s.Cmd == nil:
		return errCmd
	}
	return nil
}

// keeper is one Keep's state: the children, by key, that the loop has started and not ended, and
// the keys held by a program that runs on, with that end. kids and held are the loop's alone.
type keeper[V comparable] struct {
	set   Set[V]
	run   runFunc
	holds holdsFunc
	kids  map[string]*child[V]
	held  map[string]error
	say   reporter
}

// child is one item's child: the value it runs from, the end of its context, done, closed once its
// goroutine has returned, its last run ended and reported, and runsOn, the end of a run whose
// program runs on, which holds the key; runsOn is read only once done is closed.
type child[V comparable] struct {
	value  V
	cancel context.CancelCauseFunc
	done   chan struct{}
	runsOn error
}

// read is the list, or why it could not be read, which matches ErrList.
func (k *keeper[V]) read() (items []Item[V], err error) {
	defer func() {
		if r := recover(); r != nil {
			items, err = nil, fmt.Errorf("%w: %w: Items: %v", errList, errPanicked, r)
		}
	}()
	items, err = k.set.Items()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errList, err)
	}
	seen := make(map[string]bool, len(items))
	for i, it := range items {
		if seen[it.Key] {
			return nil, fmt.Errorf("%w: it names the key %q twice", errList, it.Key)
		}
		seen[it.Key] = true
		// A value == cannot compare would panic in match at the next read, on Keep's own goroutine.
		if !reflect.ValueOf(&items[i].Value).Elem().Comparable() {
			return nil, fmt.Errorf("%w: the value of key %q cannot be compared with ==", errList, it.Key)
		}
	}
	return items, nil
}

// match ends the children whose items left the list or changed value, waits for them to end, and
// then starts one for each listed key that has none.
func (k *keeper[V]) match(ctx context.Context, items []Item[V]) {
	listed := make(map[string]V, len(items))
	for _, it := range items {
		listed[it.Key] = it.Value
	}
	ending := map[string]*child[V]{}
	for key, c := range k.kids {
		v, ok := listed[key]
		switch {
		case !ok:
			c.cancel(errLeft)
		case v != c.value:
			c.cancel(errChanged)
		default:
			continue
		}
		ending[key] = c
		delete(k.kids, key)
	}
	for key, c := range ending {
		<-c.done
		if c.runsOn != nil {
			k.held[key] = c.runsOn
		}
	}
	for _, it := range items {
		if _, ok := k.kids[it.Key]; ok {
			continue
		}
		if _, ok := k.held[it.Key]; ok {
			continue
		}
		cctx, cancel := context.WithCancelCause(ctx)
		c := &child[V]{value: it.Value, cancel: cancel, done: make(chan struct{})}
		k.kids[it.Key] = c
		go k.keepOne(cctx, it, c)
	}
}

// endAll ends every child with ctx's cause, which each child's context carries already once ctx
// has ended, and waits for each to end; then gives each held key's end, in the keys' order, or nil.
func (k *keeper[V]) endAll() error {
	for _, c := range k.kids {
		c.cancel(nil)
	}
	for key, c := range k.kids {
		<-c.done
		if c.runsOn != nil {
			k.held[key] = c.runsOn
		}
	}
	clear(k.kids)
	var errs []error
	for _, key := range slices.Sorted(maps.Keys(k.held)) {
		errs = append(errs, fmt.Errorf("%q: %w", key, k.held[key]))
	}
	return errors.Join(errs...)
}

// keepOne runs it's child c until ctx ends: each start, its end reported, then the pause of Again.
// A run whose program runs on, out of proc's reach, is c's last: its end is c.runsOn, and keepOne
// waits for ctx without a start.
func (k *keeper[V]) keepOne(ctx context.Context, it Item[V], c *child[V]) {
	defer close(c.done)
	for {
		err := k.once(ctx, it)
		if errors.Is(err, errUnkillable) {
			c.runsOn = fmt.Errorf("%w: %w", errRunsOn, err)
			k.say.ended(k.set.Ended, it.Key, c.runsOn)
			<-ctx.Done()
			return
		}
		k.say.ended(k.set.Ended, it.Key, err)
		if ctx.Err() != nil {
			return
		}
		pause := time.NewTimer(k.set.Again)
		select {
		case <-ctx.Done():
			pause.Stop()
			return
		case <-pause.C:
		}
	}
}

// once is one start of it's child, run to its end, and why it ended.
func (k *keeper[V]) once(ctx context.Context, it Item[V]) error {
	cmd, err := k.cmd(it)
	if err != nil {
		return err
	}
	_, err = k.holds(cmd)
	if errors.Is(err, proc.ErrNoGrace) {
		cmd.Grace = 0
		_, err = k.holds(cmd)
	}
	if err != nil {
		return err
	}
	res, err := k.run(ctx, cmd)
	if err != nil && !killedAlone(res, err) {
		return err
	}
	return Exited{Code: res.Code, End: res.End, Signal: res.Signal, Status: res.Status}
}

// exitCoder is an error with an exit code, as proc.Run gives a program's death by a signal: its
// code is below 0.
type exitCoder interface {
	error
	ExitCode() int
}

// killedAlone is whether err, proc.Run's error for the run that ended res, is the program's death
// by a signal go-proc did not send and nothing else: End is proc.EndSignal, and each error err
// joins is that death, an exitCoder with a code below 0. A death joined with any other fault of
// the run is not, and Ended is given proc's error as it is. Each part is read as it is, not
// through what it wraps: a fault of the run that wraps an exit error of its own, as a caller's
// Stdout writer may, is that fault.
func killedAlone(res proc.Result, err error) bool {
	if res.End != proc.EndSignal {
		return false
	}
	parts := []error{err}
	if j, ok := err.(interface{ Unwrap() []error }); ok { //nolint:errorlint // proc.Run's own join, not one wrapped inside a part
		parts = j.Unwrap()
	}
	for _, e := range parts {
		if x, ok := e.(exitCoder); !ok || x.ExitCode() >= 0 { //nolint:errorlint // the part itself: a fault that wraps an exit error, such as a Stdout writer's, is that fault
			return false
		}
	}
	return len(parts) > 0
}

// cmd is Cmd's command for it, or its panic as an error that matches ErrPanicked.
func (k *keeper[V]) cmd(it Item[V]) (cmd proc.Cmd, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: Cmd: %v", errPanicked, r)
		}
	}()
	return k.set.Cmd(it), nil
}

// reporter calls a Set's Ended and ListError one at a time, and drops a panic of either.
type reporter struct{ mu sync.Mutex }

// ended gives f key and err, if f is not nil.
func (r *reporter) ended(f func(string, error), key string, err error) {
	if f != nil {
		r.call(func() { f(key, err) })
	}
}

// list gives f err, if f is not nil.
func (r *reporter) list(f func(error), err error) {
	if f != nil {
		r.call(func() { f(err) })
	}
}

// call calls f alone, and recovers its panic.
func (r *reporter) call(f func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	defer func() { _ = recover() }() //nolint:errcheck // a panic in the caller's Ended or ListError ends nothing of keep's
	f()
}
