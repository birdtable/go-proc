//go:build darwin || linux || windows

package proc

import (
	"context"
	"sync"
	"testing"
	"time"
)

// cmdlineReadBound is how long a listing whose context has no deadline waits on each pid's read, from
// that read's own start, or from when the listing joins it: past it, that pid is unread. A pid that
// finds the cap full waits as long for a read to end, and its read then has its own bound. The
// slowest read a probe saw on a loaded Mac took 73 ms, an idle agent's argument pages paged back in;
// a loaded hosted macOS runner took past a second, which a caller's deadline gives room for.
const cmdlineReadBound = time.Second

// cmdlineReadsMax is the most reads of command lines that run at once, in every listing together,
// a read a listing left past its end among them: a pid that would begin one more waits for one to
// end, for a bound or until its listing's deadline. A read blocked in the kernel can't be ended, so
// this bounds the goroutines and memory such reads hold.
const cmdlineReadsMax = 64

// cmdlineReads is the reads of every Cmdlines listing of this process.
var cmdlineReads = &readGate{bound: cmdlineReadBound, max: cmdlineReadsMax} //nolint:gochecknoglobals // one gate for the process's life, so a left read counts in every listing

// readGate runs each read of a command line in a goroutine of its own, which a listing waits on
// until its own end and leaves there past it. At most one read of a pid runs at once: a listing that
// finds one running joins it and takes its result, so a listing beside one that left a read starts no
// second read of that pid. At most max reads run at once: a pid that would begin one more waits for
// one to end. bound is how long a listing given no deadline waits on each read, and for a slot.
type readGate struct {
	bound time.Duration
	max   int

	mu      sync.Mutex
	running map[int]*pidRead
	// freed is closed, and dropped, as each read ends: a pid waiting for one to end waits on it.
	freed chan struct{}
	// ended is done once each read the gate started has returned: a test waits on it.
	ended sync.WaitGroup
	// full is nil but in a test of the package, and called only under testing.Testing(): each time a
	// pid finds max reads running and begins to wait for one to end, with that pid.
	full func(pid int)
}

// pidRead is one read of a pid's command line: once done is closed, what it gave.
type pidRead struct {
	done chan struct{}
	argv []string
	ok   bool
}

// begin is the read of pid: the one running, or one start begins where fewer than max run. Where max
// run, it waits for one to end: at most patience where that is positive, not at all where it is 0,
// and until ctx ends where it is negative. Once ctx has ended, or the wait has, it is nil, with no
// read begun. start is called, with g held, only where a read is begun, so what it takes for the read
// is taken before the read can begin.
func (g *readGate) begin(ctx context.Context, pid int, start func(pid int) func() ([]string, bool), patience time.Duration) *pidRead {
	var waited <-chan time.Time
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		g.mu.Lock()
		if ctx.Err() != nil {
			g.mu.Unlock()
			return nil
		}
		if p, ok := g.running[pid]; ok {
			g.mu.Unlock()
			return p
		}
		if len(g.running) < g.max {
			if g.running == nil {
				g.running = map[int]*pidRead{}
			}
			p := &pidRead{done: make(chan struct{})}
			g.running[pid] = p
			g.ended.Add(1)
			go g.run(pid, p, start(pid))
			g.mu.Unlock()
			return p
		}
		if patience == 0 {
			g.mu.Unlock()
			return nil
		}
		if g.freed == nil {
			g.freed = make(chan struct{})
		}
		freed := g.freed
		g.mu.Unlock()
		if testing.Testing() && g.full != nil {
			g.full(pid)
		}
		if timer == nil && patience > 0 {
			timer = time.NewTimer(patience)
			waited = timer.C
		}
		select {
		case <-freed:
		case <-waited:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// run is p's read, by read, in the goroutine begin left it in: once read returns, pid no longer has a
// read running, a pid waiting for one to end is woken, and p holds what read gave. A listing that
// ended before then never takes it, and no later listing does: it begins a read of its own.
func (g *readGate) run(pid int, p *pidRead, read func() ([]string, bool)) {
	defer g.ended.Done()
	p.argv, p.ok = read()
	g.mu.Lock()
	delete(g.running, pid)
	if g.freed != nil {
		close(g.freed)
		g.freed = nil
	}
	g.mu.Unlock()
	close(p.done)
}
