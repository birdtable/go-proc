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

// cmdlineReadsMax is the most reads of command lines that run at once, in every listing together,
// a read a listing left among them: a pid that would begin one more is unread at once where its
// listing's context has no deadline, and waits for one to end, until that deadline, where it has
// one. A read blocked in the kernel can't be ended, so this bounds the goroutines and memory such
// reads hold.
const cmdlineReadsMax = 64

// cmdlineReads is the reads of every Cmdlines listing of this process.
var cmdlineReads = &readGate{bound: cmdlineReadBound, max: cmdlineReadsMax} //nolint:gochecknoglobals // one gate for the process's life, so a left read counts in every listing

// readGate runs each read of a command line in a goroutine of its own, which a listing waits on
// until its own end and leaves there past it. At most one read of a pid runs at once. A listing that
// finds one running joins it, and takes its result, only while another listing still waits on it and
// within bound of its start; a read every listing waiting on it has left gives its result to none,
// and a listing that finds it names its pid unread with no second read begun. So no listing keeps
// arguments read more than bound before it joined, which a pid's new process would take. At most max
// reads run at once.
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

// pidRead is one read of a pid's command line: the end of its bound, the listings that wait on it,
// whether every one has left it, and, once done is closed, whether it ended and what it gave.
type pidRead struct {
	end     time.Time
	waiters int
	left    bool
	ended   bool
	done    chan struct{}
	argv    []string
	ok      bool
}

// begin is the read of pid for a listing to wait on: the one running, as take joins it, or one start
// begins. Where max run, it is nil at once unless wait, and otherwise waits for one to end until ctx
// does. It is nil, with no read begun, once ctx has ended, or where pid's read running can't be
// joined. start is called, with g held, only where a read is begun, so what it takes for the read is
// taken before the read can begin.
func (g *readGate) begin(ctx context.Context, pid int, start func(pid int) func() ([]string, bool), wait bool) *pidRead {
	for {
		p, freed := g.take(ctx, pid, start)
		if p != nil || freed == nil || !wait {
			return p
		}
		if g.full != nil {
			g.full(pid)
		}
		select {
		case <-freed:
		case <-ctx.Done():
			return nil
		}
	}
}

// take, with g held, is begin's one try: the read of pid joined or begun and nil; or, where max run,
// nil and the channel closed when one ends; or nil and nil, where ctx has ended or pid's read running
// was left or is past its bound.
func (g *readGate) take(ctx context.Context, pid int, start func(pid int) func() ([]string, bool)) (*pidRead, chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ctx.Err() != nil {
		return nil, nil
	}
	if p, ok := g.running[pid]; ok {
		if p.left || !time.Now().Before(p.end) {
			return nil, nil
		}
		p.waiters++
		return p, nil
	}
	if len(g.running) >= g.max {
		if g.freed == nil {
			g.freed = make(chan struct{})
		}
		return nil, g.freed
	}
	if g.running == nil {
		g.running = map[int]*pidRead{}
	}
	p := &pidRead{end: time.Now().Add(g.bound), waiters: 1, done: make(chan struct{})}
	g.running[pid] = p
	g.ended.Add(1)
	go g.run(pid, p, start(pid))
	return p, nil
}

// leave is a listing's end of its wait on p: where p has ended, what it gave and true; otherwise
// false, and the listing no longer waits on p, which once no listing does is left, its result for
// none.
func (g *readGate) leave(p *pidRead) ([]string, bool, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if p.ended {
		return p.argv, p.ok, true
	}
	p.waiters--
	if p.waiters == 0 {
		p.left = true
	}
	return nil, false, false
}

// run is p's read, by read, in the goroutine take left it in: once read returns, pid no longer has a
// read running, a pid waiting for one to end is woken, and p holds what read gave unless p was left,
// where it is dropped.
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
