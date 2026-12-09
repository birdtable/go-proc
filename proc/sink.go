package proc

import (
	"errors"
	"fmt"
	"io"
	"sync"
)

// errWriteLeft is why a sink failed whose writer's Write left without returning, by
// runtime.Goexit or a panic.
var errWriteLeft = errors.New("its Write did not return: it called runtime.Goexit or panicked")

// sink gives a caller's writer (Cmd.Stdout, Cmd.Stderr) what Run keeps of each stream that names
// it, from a goroutine of its own: a pipe's copy only appends to pending, so a writer that is slow
// holds no read, drain or kill. Under Cmd.Stream a pipe's copy puts its own buffer in pending, with
// no copy, and waits until the writer has been given it, so the read waits on the writer and what
// is held is the copy's buffer. One writer of both streams has one sink, so one goroutine writes it.
type sink struct {
	w             io.Writer
	mu            sync.Mutex
	more          *sync.Cond // broadcast at each change: bytes pending, a Write done, the start, the end, a failure
	pending       []byte
	of            [2]bool // the streams pending holds bytes of
	ended, failed bool
	started       bool
	// dropped is a sink of a run refused after its start, which is never started: a put returns at
	// once and gives nothing.
	dropped bool
	// waiting is whether a copy of stream i waits in put on the writer.
	waiting [2]bool
	// placed counts the puts that placed bytes in pending, and wrote the Writes give made, in order:
	// a put is done once wrote reaches its own count.
	placed, wrote uint64
	// held, a test's seam, is handed what pending holds each time bytes are placed in it.
	held func(n int)
	err  error
	done chan struct{}
}

// sinksFor are the sinks of a run's two streams, nil for a nil writer, and one sink for both when
// stdout and stderr are the same comparable writer, as os/exec's interfaceEqual reads it.
func sinksFor(stdout, stderr io.Writer) [2]*sink {
	var s [2]*sink
	for i, w := range []io.Writer{stdout, stderr} {
		if w != nil {
			s[i] = &sink{w: w, done: make(chan struct{})}
			s[i].more = sync.NewCond(&s[i].mu)
		}
	}
	if s[1] != nil && func() (same bool) {
		defer func() { _ = recover() }() //nolint:errcheck // a panic here is == of values not comparable
		return stdout == stderr
	}() {
		s[1] = s[0]
	}
	return s
}

// add queues a copy of p, bytes Run keeps of stream i.
func (s *sink) add(i int, p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.failed && len(p) > 0 {
		s.pending, s.of[i] = append(s.pending, p...), true
		s.heldNow()
		s.more.Broadcast()
	}
}

// put hands p, bytes of stream i, to the writer with no copy, under Cmd.Stream, and returns once
// the writer has been given it, or the sink has failed or been dropped: p is the copy's own buffer,
// which it reads into again only once put returns. A put waits for the sink's start, and for the
// bytes of another stream's put to be taken, before it places its own.
func (s *sink) put(i int, p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(p) == 0 {
		return
	}
	s.waiting[i] = true
	defer func() { s.waiting[i] = false }()
	for !s.dropped && !s.failed && (!s.started || s.pending != nil) {
		s.more.Wait()
	}
	if s.dropped || s.failed {
		return
	}
	s.pending, s.of[i] = p, true
	s.placed++
	mine := s.placed
	s.heldNow()
	s.more.Broadcast()
	for !s.failed && s.wrote < mine {
		s.more.Wait()
	}
}

// heldNow hands held, a test's, what pending holds now. s.mu is held.
func (s *sink) heldNow() {
	if s.held != nil {
		s.held(len(s.pending))
	}
}

// waits is whether a copy of stream i waits in put on the writer.
func (s *sink) waits(i int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.waiting[i]
}

// drop lets go every put of a sink never started, as a run refused after its start gives its
// writer nothing: each returns at once, and gives nothing.
func (s *sink) drop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropped = true
	s.more.Broadcast()
}

// start starts the giving, once the run's tree has started as asked: a run refused after its start
// gives the writer nothing, as its Result holds nothing.
func (s *sink) start() {
	s.mu.Lock()
	s.started = true
	s.more.Broadcast()
	s.mu.Unlock()
	go s.give()
}

// give hands the writer all that is pending in one Write, until finish is called and nothing is
// left, or the writer fails.
func (s *sink) give() {
	defer close(s.done)
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		for len(s.pending) == 0 && !s.ended {
			s.more.Wait()
		}
		if len(s.pending) == 0 {
			return
		}
		p, of := s.pending, s.of
		s.pending, s.of = nil, [2]bool{}
		s.more.Broadcast()
		err := s.write(p, of)
		s.wrote++
		s.more.Broadcast()
		if err != nil {
			return
		}
	}
}

// write gives p, bytes of the streams of, to the writer with s.mu let go, and takes s.mu again
// however Write leaves. A Write that fails, writes short or does not return (runtime.Goexit, a
// panic) fails the sink, which is given no more, and lets go every put; a panic stays the
// writer's own, not recovered.
func (s *sink) write(p []byte, of [2]bool) (err error) {
	err = errWriteLeft
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if err != nil {
			name := map[[2]bool]string{{true, false}: "Stdout", {false, true}: "Stderr", {true, true}: "Stdout and Stderr"}[of]
			s.failed, s.pending, s.err = true, nil, fmt.Errorf("proc: the writer of %s failed, and was given no more: %w", name, err)
			s.more.Broadcast()
		}
	}()
	var n int
	if n, err = s.w.Write(p); err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
	return err
}

// finish waits until the writer has been given all that was queued, or failed, and is why it
// failed. Nothing is queued after it. A sink never started gives nothing.
func (s *sink) finish() error {
	if s == nil || !s.started {
		return nil
	}
	s.mu.Lock()
	s.ended = true
	s.more.Broadcast()
	s.mu.Unlock()
	<-s.done
	return s.err
}
