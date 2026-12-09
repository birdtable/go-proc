//go:build darwin || linux || windows

package proc

import (
	"slices"
	"sync"
	"time"
)

// cmdlineReadBound is the longest Cmdlines waits on one process's read: past it, the process is
// unread, and the listing goes on to the next pid. The slowest read a probe saw on a loaded Mac
// took 73 ms, an idle agent's argument pages paged back in.
const cmdlineReadBound = time.Second

// cmdlineReadsMax is the most reads of command lines that run at once, in every listing together,
// a read Cmdlines left past its bound among them: a pid that would start one more is unread at once.
// A read blocked in the kernel can't be ended, so this bounds the goroutines and memory such reads
// hold.
const cmdlineReadsMax = 64

// cmdlineReads is the reads of every Cmdlines listing of this process.
var cmdlineReads = &readGate{bound: cmdlineReadBound, max: cmdlineReadsMax} //nolint:gochecknoglobals // one gate for the process's life, so a left read counts in every listing

// readState is what a read of one process's command line gave: its arguments, none, as for a
// process refused, gone or past a cap, or nothing in time.
type readState int

const (
	readKept readState = iota
	readNone
	readLate
)

// readGate runs each read of a command line in a goroutine of its own, which the listing waits on
// until bound has passed since the read began, and leaves there past it. At most one read of a pid
// runs at once: a listing that finds one running waits on it, to the same end, and takes its result,
// so a second listing beside one that left a read neither waits on that pid nor starts a second read
// of it. At most max reads run at once.
type readGate struct {
	bound time.Duration
	max   int

	mu      sync.Mutex
	running map[int]*pidRead
	// ended is done once each read the gate started has returned: a test waits on it.
	ended sync.WaitGroup
}

// pidRead is one read of a pid's command line: the time it is left at, and, once done is closed,
// what it gave.
type pidRead struct {
	end   time.Time
	done  chan struct{}
	argv  []string
	state readState
}

// argv is pid's arguments and what the read gave: the read running for pid, or one start begins
// and run reads in a goroutine of its own, waited on until its end. A read that returns past its end
// gives readLate, its result dropped, never kept for a later listing. A pid with no read running,
// where max run already, is readLate at once, with no read started. start is called, with g held,
// only where a read is begun, so what it takes for the read is taken before the read can begin.
func (g *readGate) argv(pid int, start func(pid int) func() ([]string, bool)) ([]string, readState) {
	g.mu.Lock()
	p, ok := g.running[pid]
	if !ok {
		if len(g.running) >= g.max {
			g.mu.Unlock()
			return nil, readLate
		}
		if g.running == nil {
			g.running = map[int]*pidRead{}
		}
		p = &pidRead{end: time.Now().Add(g.bound), done: make(chan struct{})}
		g.running[pid] = p
		g.ended.Add(1)
		go g.run(pid, p, start(pid))
	}
	g.mu.Unlock()
	t := time.NewTimer(time.Until(p.end))
	defer t.Stop()
	select {
	case <-p.done:
	case <-t.C:
		select {
		case <-p.done:
		default:
			return nil, readLate
		}
	}
	if p.state != readKept {
		return nil, p.state
	}
	return slices.Clone(p.argv), readKept
}

// run is p's read, by read, in the goroutine argv left it in: once read returns, pid no longer
// has a read running, and p holds what read gave, or readLate where it returned past p's end.
func (g *readGate) run(pid int, p *pidRead, read func() ([]string, bool)) {
	defer g.ended.Done()
	argv, ok := read()
	g.mu.Lock()
	delete(g.running, pid)
	g.mu.Unlock()
	switch {
	case time.Now().After(p.end):
		p.state = readLate
	case ok:
		p.argv, p.state = argv, readKept
	default:
		p.state = readNone
	}
	close(p.done)
}
