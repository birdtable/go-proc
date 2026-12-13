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
// held to cmdlinesBudget. A ctx already ended begins no read and is its error. Where ctx has no
// deadline, the pids are read one after another, each read waited on until g.bound of its start, a
// pid that finds max reads running, max of them stalled, is unread at once, and one that finds a read
// of it it can't join is unread at once; where it has one, each pid's read is begun in order of pid,
// none waiting on another's end, a pid that finds max running waits for one to end, one that finds a
// read of it it can't join waits for that read to end and then begins its own, and each read is
// waited on until ctx ends. A cancel of ctx ends the listing
// at once, and the listing leaves each read it no longer waits on before it returns. start begins the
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
	_, timed := ctx.Deadline()
	wait, cancel := context.WithCancel(ctx)
	defer cancel()
	slices.Sort(pids)
	l := newListing(pids)
	var waits sync.WaitGroup
	for i, pid := range pids {
		if !l.wants(i) || wait.Err() != nil {
			break
		}
		switch p, prior := g.begin(wait, pid, start, timed); {
		case p == nil && prior == nil:
			l.late(i)
		case timed:
			waits.Go(func() { l.follow(wait, g, i, p, prior, start) })
		default:
			l.await(wait, g, i, p, true)
		}
	}
	select {
	case <-l.all:
	case <-wait.Done():
	}
	cancel()
	waits.Wait()
	return l.end(ctx)
}

// follow is the listing's wait on pids[i] under a deadline, until ctx ends: on p; or, where p is nil,
// for prior, a read of pids[i] it can't join, to end, taking nothing from it, and then on a read
// begin gives it, its own or one it joins.
func (l *listing) follow(ctx context.Context, g *readGate, i int, p *pidRead, prior <-chan struct{}, start func(pid int) func() ([]string, bool)) {
	for p == nil {
		select {
		case <-prior:
		case <-ctx.Done():
			l.late(i)
			return
		}
		if !l.wants(i) {
			return
		}
		if p, prior = g.begin(ctx, l.pids[i], start, true); p == nil && prior == nil {
			l.late(i)
			return
		}
	}
	l.await(ctx, g, i, p, false)
}

// await is the listing's wait on pids[i]'s read p, until p ends, ctx does, or, where bounded, p's
// bound passes: what p gave, where it ended; otherwise pids[i] unread, and the listing leaves p.
func (l *listing) await(ctx context.Context, g *readGate, i int, p *pidRead, bounded bool) {
	var late <-chan time.Time
	if bounded {
		t := time.NewTimer(time.Until(p.end))
		defer t.Stop()
		late = t.C
	}
	select {
	case <-p.done:
	case <-late:
	case <-ctx.Done():
	}
	if argv, ok, read := g.leave(p, !bounded); read {
		l.put(i, argv, ok)
		return
	}
	l.late(i)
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

// late is pids[i] unread: its read had not ended when the listing's wait on it did, or none began.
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
