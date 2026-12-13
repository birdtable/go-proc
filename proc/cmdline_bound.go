//go:build darwin || linux || windows

package proc

import (
	"context"
	"sync"
	"time"
)

// cmdlineReadBound is the longest a listing whose context has no deadline waits on one process's
// read, from that read's start: past it, the process is unread, and the listing goes on to the next
// pid. The slowest read a probe saw on a loaded Mac took 73 ms, an idle agent's argument pages paged
// back in; a loaded hosted macOS runner took past a second, which a caller's deadline gives room for.
const cmdlineReadBound = time.Second

// cmdlineReadsMax is the cap on reads of command lines that run at once, in every listing together,
// a read a listing left among them. A pid of a listing whose context has a deadline begins its read
// only while fewer than max run, and otherwise waits for one to end, until that deadline. A pid of a
// listing with none is unread at once only where max run and max of them are stalled, no listing
// still waiting on them within its own bound. A read begun under a deadline is live while a listing
// with one waits on it, past bound or not, and any read is live within bound of its start while a
// listing waits on it. Otherwise the pid begins its read past the cap, so that a deadline listing's
// live reads never leave it unread. A read blocked in the kernel can't be ended, so this bounds the
// goroutines and memory such reads hold: at most max begun by listings with a deadline, and fewer
// than max more, left past their bound, and one for each listing with no deadline in flight, begun by
// those with none.
const cmdlineReadsMax = 64

// cmdlineReads is the reads of every Cmdlines listing of this process.
var cmdlineReads = &readGate{bound: cmdlineReadBound, max: cmdlineReadsMax} //nolint:gochecknoglobals // one gate for the process's life, so a left read counts in every listing

// readGate runs each read of a command line in a goroutine of its own, which a listing waits on
// until its own end and leaves there past it. At most one read of a pid runs at once. A listing that
// finds one running joins it, and takes its result, only while another listing still waits on it and
// within bound of its start; a read every listing waiting on it has left gives its result to none.
// A listing that finds a read it can't join names its pid unread with no second read begun where its
// context has no deadline, and where it has one waits for that read to end, taking nothing from it,
// and then begins its own. So no listing keeps arguments read more than bound before it joined, which
// a pid's new process would take. How many reads run at once is cmdlineReadsMax's cap, max.
type readGate struct {
	bound time.Duration
	max   int

	mu      sync.Mutex
	running map[int]*pidRead
	// freed is closed, and dropped, as each read ends: a pid waiting for one to end waits on it.
	freed chan struct{}
	// ended is done once each read the gate started has returned: a test waits on it.
	ended sync.WaitGroup
	// full is nil but where a test of the package sets it on a gate of its own: each time a pid finds
	// max reads running and begins to wait for one to end, with that pid.
	full func(pid int)
}

// pidRead is one read of a pid's command line: the end of its bound, whether a listing with a
// deadline began it, the listings that wait on it and how many of them have a deadline, whether every
// one has left it, and, once done is closed, whether it ended and what it gave.
type pidRead struct {
	end      time.Time
	deadline bool
	waiters  int
	timed    int
	left     bool
	ended    bool
	done     chan struct{}
	argv     []string
	ok       bool
}

// joinable, with the gate held, is whether a listing may join p at now: a listing still waits on it,
// and its bound has not passed.
func (p *pidRead) joinable(now time.Time) bool {
	return !p.left && now.Before(p.end)
}

// live, with the gate held, is whether a listing still waits on p at now within its own bound: p was
// begun under a deadline and a listing with one still waits on it, or p is joinable. A read begun
// with no deadline is live only within bound, whoever joined it, so that no more than max reads past
// bound are live by a deadline: those begun under one, which begin only below max.
func (p *pidRead) live(now time.Time) bool {
	return (p.deadline && p.timed > 0) || p.joinable(now)
}

// begin is the read of pid for a listing to wait on: the one running, as take joins it, or one start
// begins. Where max run, it is nil at once unless timed, and otherwise waits for one to end until ctx
// does. Where pid's read running can't be joined, it is nil at once unless timed, and otherwise nil
// and that read's done, which the listing waits on, taking nothing from it, before it calls begin
// again. It is nil, with no read begun, once ctx has ended. start is called, with g held, only where a
// read is begun, so what it takes for the read is taken before the read can begin.
func (g *readGate) begin(ctx context.Context, pid int, start func(pid int) func() ([]string, bool), timed bool) (*pidRead, <-chan struct{}) {
	for {
		p, freed, prior := g.take(ctx, pid, start, timed)
		switch {
		case p != nil:
			return p, nil
		case prior != nil:
			return nil, prior
		case freed == nil || !timed:
			return nil, nil
		}
		if g.full != nil {
			g.full(pid)
		}
		select {
		case <-freed:
		case <-ctx.Done():
			return nil, nil
		}
	}
}

// take, with g held, is begin's one try: the read of pid joined or begun; or, where the cap holds it,
// the channel closed when a read ends; or, where pid's read running can't be joined and timed, that
// read's done; or none, where ctx has ended, or that read can't be joined and not timed. Where max
// run, a pid timed waits, and one not timed begins its read unless max of them are stalled.
func (g *readGate) take(ctx context.Context, pid int, start func(pid int) func() ([]string, bool), timed bool) (*pidRead, chan struct{}, <-chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ctx.Err() != nil {
		return nil, nil, nil
	}
	now := time.Now()
	if p, ok := g.running[pid]; ok {
		switch {
		case p.joinable(now):
			p.waiters++
			if timed {
				p.timed++
			}
			return p, nil, nil
		case timed:
			return nil, nil, p.done
		default:
			return nil, nil, nil
		}
	}
	if len(g.running) >= g.max && (timed || g.stalled(now) >= g.max) {
		if g.freed == nil {
			g.freed = make(chan struct{})
		}
		return nil, g.freed, nil
	}
	if g.running == nil {
		g.running = map[int]*pidRead{}
	}
	p := &pidRead{end: now.Add(g.bound), waiters: 1, done: make(chan struct{})}
	if timed {
		p.deadline, p.timed = true, 1
	}
	g.running[pid] = p
	g.ended.Add(1)
	go g.run(pid, p, start(pid))
	return p, nil, nil
}

// stalled, with g held, is how many reads running no listing still waits on at now within its own
// bound: each that is not live.
func (g *readGate) stalled(now time.Time) int {
	n := 0
	for _, p := range g.running {
		if !p.live(now) {
			n++
		}
	}
	return n
}

// leave is a listing's end of its wait on p: where p has ended, what it gave and true; otherwise
// false, and the listing, timed where it has a deadline, no longer waits on p, which once no listing
// does is left, its result for none.
func (g *readGate) leave(p *pidRead, timed bool) ([]string, bool, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if p.ended {
		return p.argv, p.ok, true
	}
	p.waiters--
	if timed {
		p.timed--
	}
	if p.waiters == 0 {
		p.left = true
	}
	return nil, false, false
}

// run is p's read, by read, in the goroutine take left it in: once read returns, pid no longer has a
// read running, a pid waiting for one to end is woken, and p holds what read gave unless p was left,
// where it is dropped. p's done is closed last, once pid no longer has a read running.
func (g *readGate) run(pid int, p *pidRead, read func() ([]string, bool)) {
	defer g.ended.Done()
	argv, ok := read()
	g.mu.Lock()
	delete(g.running, pid)
	p.ended = true
	if !p.left {
		p.argv, p.ok = argv, ok
	}
	if g.freed != nil {
		close(g.freed)
		g.freed = nil
	}
	g.mu.Unlock()
	close(p.done)
}
