package proc

import (
	"fmt"
	"os"
	"slices"
	"sync"
	"time"
)

// Sampler is a Sampling of a process the caller did not start, and of its tree, that Attach
// began. It only reads: it signals nothing and joins the process to nothing. It holds the process
// from Attach until the sampling ends, and keeps it from nothing: it may end, or be ended, at any
// time. On Windows it holds a handle that may only query the process, opened at Attach and closed
// at Stop or at the end, which keeps the pid from being given again while it is open. On Linux it
// holds a pidfd, which says once the process has ended, but keeps its pid from nothing. On macOS,
// and on Linux where the kernel or a filter refuses pidfd_open, it holds the process by its start
// time alone, read again before and after each tick, so a pid given again is told apart by its
// start.
type Sampler struct {
	sm    *sampler
	ended chan struct{}
	stop  sync.Once
}

// startHold is what a Sampler holds its process by: still is whether the pid still names the
// process attached, which has not ended, and release frees what it holds.
type startHold interface {
	still() bool
	release() error
}

var errZeroEvery = fmt.Errorf("%w: Attach's Sampling has an Every of 0, which samples nothing", errRefused)

// Attach starts sampling process pid and its tree every s.Every, the first tick at once, as a
// run's Sampling samples its program. The set is pid and its descendants, listed again at every
// tick, and on macOS each process whose responsible process is in the set where pid is its own
// responsible process. The figure is the same one, and so is the MemorySample at each tick.
//
// The process is held by its start, as Sampler says, checked before each tick and again after it.
// A tick that ends with the process ended, its own figure gone, as a zombie's is, or refused, as
// it is once the process runs a set-id program, or its pid naming another is not kept, and the
// sampling ends with the samples before it, so a pid given again is never sampled as the one
// attached, and no sample holds a figure of it that was not read. Attach samples the process that
// has the pid when Attach reads it.
//
// Attach refuses, sampling nothing and giving no partial figure: a Sampling a run refuses (an
// Every under SampleFloor, a negative Limit, or a system that gives no figure, which wraps
// ErrRefused and errors.ErrUnsupported); a zero Every, which samples nothing, wrapping ErrRefused;
// a pid no process has, or below 1, ErrNoProcess; a process whose own figure the system will not
// give the caller, as another user's process is to a caller not root, or that Windows will not
// open, which wraps os.ErrPermission. A descendant whose figure is refused later is in that tick's
// Unread, as in a run's.
func Attach(pid int, s Sampling) (*Sampler, error) {
	return attach(pid, s, attachSeams{hold: holdStart})
}

// attachSeams is what a test of the package stands in for in attach.
type attachSeams struct {
	// hold holds the process attached, as holdStart does.
	hold func(int) (startHold, error)
	// read, where set, is each tick's sample as attach judges it, given the one read.
	read func(MemorySample) MemorySample
	// ticked, where set, is handed each sample kept.
	ticked func(MemorySample)
}

// attach is Attach, by the seams in at.
func attach(pid int, s Sampling, at attachSeams) (*Sampler, error) {
	if err := samplingRefused(s); err != nil {
		return nil, err
	}
	switch {
	case s.Every == 0:
		return nil, errZeroEvery
	case pid < 1:
		return nil, errNoProcess
	}
	h, err := at.hold(pid)
	if err != nil {
		return nil, err
	}
	a := &Sampler{sm: &sampler{done: make(chan struct{})}, ended: make(chan struct{})}
	one, ok := a.read(pid, s, at)
	switch {
	case ok && slices.Contains(one.Unread, pid):
		err = fmt.Errorf("proc: the system refused process %d's footprint, so Attach samples nothing: %w", pid, os.ErrPermission)
	case !ok || !ownRead(one, pid) || !h.still():
		err = errNoProcess
	}
	if err != nil {
		_ = h.release() // what only read the process is closed; the refusal is the error
		return nil, err
	}
	if at.ticked != nil {
		at.ticked(one)
	}
	a.sm.wg.Go(func() { a.run(pid, s, h, at) })
	return a, nil
}

// read is a tick of pid's tree, as at.read gives it where that is set.
func (a *Sampler) read(pid int, s Sampling, at attachSeams) (MemorySample, bool) {
	one, ok := a.sm.tick(pid, s.Limit)
	if ok && at.read != nil {
		one = at.read(one)
	}
	return one, ok
}

// run reads a tick every s.Every until Stop, or until the process attached has ended, its own
// figure is gone or refused, or its pid names another, then releases h and closes ended. A tick
// read as it ended is not kept.
func (a *Sampler) run(pid int, s Sampling, h startHold, at attachSeams) {
	defer close(a.ended)
	defer h.release() //nolint:errcheck // what only read the process is closed; Stop gives the samples
	tick := time.NewTicker(s.Every)
	defer tick.Stop()
	for {
		select {
		case <-a.sm.done:
			return
		case <-tick.C:
		}
		if !h.still() {
			return
		}
		before, answered := a.sm.mem, a.sm.answered
		one, ok := a.read(pid, s, at)
		if !ok || !ownRead(one, pid) || !h.still() {
			a.sm.mem, a.sm.answered = before, answered
			return
		}
		if at.ticked != nil {
			at.ticked(one)
		}
	}
}

// ownRead is whether one holds pid's own figure, read: not where it exited between the listing and
// its reading, was not listed, or the system refused its figure.
func ownRead(one MemorySample, pid int) bool {
	_, read := one.Bytes[pid]
	return read
}

// Done is closed once the sampling has ended: on its own, as the process ended or its pid names
// another, or by Stop. What it held the process by is closed before it is.
func (a *Sampler) Done() <-chan struct{} { return a.ended }

// Stop ends the sampling, if it has not ended, and gives what it read, as Memory gives a run's
// Sampling: each sample kept, the largest Total as Peak, and Over against the Sampling's Limit.
// Stop may be called again, and gives the same Memory. A Sampler not stopped samples until its
// process ends.
func (a *Sampler) Stop() Memory {
	a.stop.Do(func() { close(a.sm.done) })
	a.sm.wg.Wait()
	return a.sm.mem
}

// bornHold holds a process by its start, as start reads it, and holds nothing open.
type bornHold struct {
	pid   int
	born  Born
	start func(int) (Born, error)
}

// holdByBorn reads pid's start by start, which is the error where it fails.
func holdByBorn(pid int, start func(int) (Born, error)) (startHold, error) {
	b, err := start(pid)
	if err != nil {
		return nil, err
	}
	return bornHold{pid: pid, born: b, start: start}, nil
}

func (b bornHold) still() bool {
	n, err := b.start(b.pid)
	return err == nil && n.Equal(b.born)
}

func (bornHold) release() error { return nil }
