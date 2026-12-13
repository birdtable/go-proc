//go:build darwin || linux || windows

package proc

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

// cmdlinesBudget is the most a Cmdlines listing holds in all: each argument's bytes and a
// cmdlineHeader for it. Past it, the listing ends with ErrCmdlinesBudget, partial.
const cmdlinesBudget = 64 << 20

// cmdlineHeader is what Cmdlines counts for each argument it keeps besides its bytes: a string's
// header, 16 bytes on a 64-bit system.
const cmdlineHeader = 16

// errCmdlinesBudget is what listCmdlines returns for ErrCmdlinesBudget: the value it was given
// here, so a value stored in ErrCmdlinesBudget later, nil included, never makes a partial list
// read as whole.
var errCmdlinesBudget = ErrCmdlinesBudget

// listCmdlines is each of pids whose read gives arguments, read through g and kept in order of pid,
// held to cmdlinesBudget. A ctx already ended begins no read and is its error. Each pid's read is
// begun in order of pid, none waiting on another's end, as g.begin begins it. Where ctx has a
// deadline, a pid waits for a slot, and its read is waited on, until ctx ends. Where it has none, a
// pid waits at most g.bound for a slot, and its read, begun or joined, is waited on for g.bound from
// then, so no pid's second is spent on another's; once a pid has waited a whole g.bound with no read
// ending, each read running began past its own bound, and the pids after it wait for no slot. The
// listing returns once each pid is read or past its bound, or at once when ctx ends. start begins the
// read of a pid, as begin says.
//
// A pid whose read gives none is left out. One not read by the end is left out and named in a
// *CmdlinesUnreadError, joined with ctx's error where ctx has ended. Where the entries of the lowest
// pids would take what the list holds past the budget, the list ends before the entry that passes it,
// partial, with ErrCmdlinesBudget joined: no pid from there on is kept or named. An unread pid costs
// nothing.
func listCmdlines(ctx context.Context, g *readGate, pids []int, start func(pid int) func() ([]string, bool)) ([]Cmdline, error) {
	if err := ctx.Err(); err != nil {
		return nil, err //nolint:wrapcheck // the caller's own ctx error, as an ended ctx gives it
	}
	wait, cancel := context.WithCancel(ctx)
	defer cancel()
	bound := time.Duration(-1)
	if _, ok := ctx.Deadline(); !ok {
		bound = g.bound
	}
	patience := bound
	slices.Sort(pids)
	l := newListing(pids)
	for i, pid := range pids {
		if !l.wants(i) {
			break
		}
		p := g.begin(wait, pid, start, patience)
		if p == nil {
			if wait.Err() != nil {
				break
			}
			patience = 0
			l.late(i)
			continue
		}
		go l.await(wait, i, p, bound)
	}
	select {
	case <-l.all:
	case <-wait.Done():
	}
	return l.end(ctx)
}

// await is the wait of the listing on pids[i]'s read p: what it gives once it ends, or pids[i] unread
// once bound has passed where bound is not negative, or nothing once ctx ends.
func (l *listing) await(ctx context.Context, i int, p *pidRead, bound time.Duration) {
	var late <-chan time.Time
	if bound >= 0 {
		t := time.NewTimer(bound)
		defer t.Stop()
		late = t.C
	}
	select {
	case <-p.done:
		l.put(i, p.argv, p.ok)
	case <-late:
		l.late(i)
	case <-ctx.Done():
	}
}

// pidState is what a listing has of one of its pids.
type pidState int

const (
	pidPending pidState = iota
	pidKept
	pidNone
	pidLate
)

// listing is what one listCmdlines holds of its pids, in order of pid, as their reads end in any
// order. held is the bytes of the entries kept below cut, which never stays past cmdlinesBudget: an
// entry that takes it past ends the list at the entry that passes it in order of pid, and drops each
// entry from there on, so the listing never holds more than the budget whatever order its reads end
// in. A pid pending below cut is not yet read, and costs nothing.
type listing struct {
	mu    sync.Mutex
	pids  []int
	state []pidState
	argv  [][]string
	size  []int
	held  int
	cut   int
	left  int
	all   chan struct{}
	ended bool
}

// newListing is a listing of pids, sorted, none of them read.
func newListing(pids []int) *listing {
	l := &listing{
		pids:  pids,
		state: make([]pidState, len(pids)),
		argv:  make([][]string, len(pids)),
		size:  make([]int, len(pids)),
		cut:   len(pids),
		left:  len(pids),
		all:   make(chan struct{}),
	}
	l.settle()
	return l
}

// wants is whether the read of pids[i] can still be kept: the listing has not ended, and the budget
// has not ended the list at or below it.
func (l *listing) wants(i int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.ended && i < l.cut
}

// put is what the read of pids[i] gave: argv, where ok, or none. One past the listing's end or the
// budget's is dropped.
func (l *listing) put(i int, argv []string, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ended || i >= l.cut || l.state[i] != pidPending {
		return
	}
	l.left--
	if !ok {
		l.state[i] = pidNone
		l.settle()
		return
	}
	n := 0
	for _, a := range argv {
		n += len(a) + cmdlineHeader
	}
	l.state[i], l.argv[i], l.size[i] = pidKept, argv, n
	l.held += n
	for l.held > cmdlinesBudget {
		l.cut--
		switch l.state[l.cut] {
		case pidKept:
			l.held -= l.size[l.cut]
			l.argv[l.cut] = nil
		case pidPending:
			l.left--
		case pidNone, pidLate:
		}
	}
	l.settle()
}

// late is pids[i] unread: its bound passed before its read ended, or before a slot for it did.
func (l *listing) late(i int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ended || i >= l.cut || l.state[i] != pidPending {
		return
	}
	l.left--
	l.state[i] = pidLate
	l.settle()
}

// settle closes all once no pid below cut is pending.
func (l *listing) settle() {
	if l.left == 0 {
		select {
		case <-l.all:
		default:
			close(l.all)
		}
	}
}

// end ends the listing: no read is taken from here on. It is each entry kept below cut, in order of
// pid, each its own copy, since a read joined by two listings gives both the same arguments; and an
// error: a *CmdlinesUnreadError naming each pid below cut not read, with ctx's error where ctx has
// ended, and ErrCmdlinesBudget where the budget cut the list, joined, or nil.
func (l *listing) end(ctx context.Context) ([]Cmdline, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ended = true
	list := make([]Cmdline, 0, l.cut)
	var unread []int
	for i, pid := range l.pids[:l.cut] {
		switch l.state[i] {
		case pidKept:
			list = append(list, Cmdline{Pid: pid, Argv: slices.Clone(l.argv[i])})
		case pidPending, pidLate:
			unread = append(unread, pid)
		case pidNone:
		}
	}
	l.argv = nil
	var errs []error
	if len(unread) > 0 {
		errs = append(errs, &CmdlinesUnreadError{Pids: unread})
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
		}
	}
	if l.cut < len(l.pids) {
		errs = append(errs, errCmdlinesBudget)
	}
	switch len(errs) {
	case 0:
		return list, nil
	case 1:
		return list, errs[0]
	default:
		return list, errors.Join(errs...)
	}
}
