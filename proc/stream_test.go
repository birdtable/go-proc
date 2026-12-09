package proc

import (
	"bytes"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// patterned is n bytes whose period, 251 times 256, passes a read's buffer and a pipe's, so a
// byte given out of order, twice or not at all shows.
func patterned(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i/251 + i%251)
	}
	return b
}

// TestStreamGivesAStreamManyTimesTheReadsBufferWholeAndInOrder: under Stream, the stdin helper
// fed 4 MiB, 128 times the read's buffer, echoes it to a writer that is given all of it in order,
// no Write more than one read's buffer; Result keeps none of it.
//
// What it costs when this fails: a caller who streams a long output, a build's log or a dump, is
// given it with bytes lost, repeated or out of order, or Run keeps the whole of it beside the
// writer, the memory Stream is asked for to spare.
func TestStreamGivesAStreamManyTimesTheReadsBufferWholeAndInOrder(t *testing.T) {
	t.Parallel()
	const size = 4 << 20
	want := patterned(size)
	c := helperCmd(t, "stdin")
	c.Stdin, c.MaxOutput, c.Stream = bytes.NewReader(want), 2*size, true
	var (
		given  []byte
		widest int
	)
	c.Stdout = writeFunc(func(p []byte) (int, error) {
		given, widest = append(given, p...), max(widest, len(p))
		return len(p), nil
	})
	res, err := Run(t.Context(), c)
	if err != nil || res.Code != 0 || res.Stdout != nil || !bytes.Equal(given, want) || widest > readBuffer {
		t.Errorf("%v, Code %d, Result.Stdout %d bytes, the writer %d bytes (the same as fed: %t), its widest Write %d: want no error, Code 0, Result.Stdout nil, the 4 MiB fed in order, no Write past %d",
			err, res.Code, len(res.Stdout), len(given), bytes.Equal(given, want), widest, readBuffer)
	}
}

// TestStreamHoldsNoMoreThanTheReadsBufferWhileItsWriterBlocks: under Stream, the write helper
// writes 1 MiB to stdout while the writer is held in its first Write; what Run holds for the
// writer, as the held seam is handed it each time bytes are placed for it, is never more than the
// read's buffer, 32 KiB, before the release or after it. Released, the writer is given the whole
// MiB and Result keeps none. The release comes a second after the first Write, or as soon as more
// than the buffer is held: the second only gives a copy that queues, as without Stream, the time to
// read past the buffer, and the bound holds at any timing.
//
// What it costs when this fails: a caller who streams to a slow writer, a terminal or a socket,
// holds in memory all the program writes while the writer is slow, up to MaxOutput, which is
// what Stream is asked for to spare.
func TestStreamHoldsNoMoreThanTheReadsBufferWhileItsWriterBlocks(t *testing.T) {
	t.Parallel()
	const size = 1 << 20
	c := helperCmd(t, "write", strconv.Itoa(size), "0", "exit")
	c.Stream = true
	var (
		mu    sync.Mutex
		most  int
		given int
	)
	past := make(chan struct{})
	c.seam = &seams{held: func(n int) {
		mu.Lock()
		defer mu.Unlock()
		if n > readBuffer && most <= readBuffer {
			close(past)
		}
		most = max(most, n)
	}}
	first := true
	c.Stdout = writeFunc(func(p []byte) (int, error) {
		if first {
			first = false
			select {
			case <-past:
			case <-time.After(time.Second):
			}
		}
		given += len(p)
		return len(p), nil
	})
	res, err := Run(t.Context(), c)
	mu.Lock()
	defer mu.Unlock()
	if err != nil || res.Code != 0 || res.Stdout != nil || given != size || most > readBuffer || most == 0 {
		t.Errorf("%v, Code %d, Result.Stdout %d bytes, the writer %d bytes, the most held %d: want no error, Code 0, Result.Stdout nil, the writer %d, the most held above 0 and at most %d",
			err, res.Code, len(res.Stdout), given, most, size, readBuffer)
	}
}

// TestStreamGivesMaxOutputAndEndsTheRunWithWhyCap: under Stream with a MaxOutput of 1000, the
// write helper writes 100000 bytes to stdout; the writer is given exactly the first 1000, Result
// keeps none, and the run ends with WhyCap, as without Stream.
//
// What it costs when this fails: a caller who streams a program's output, as to a socket, is
// given past the cap it set to bound what the program may send, or is given less, or the run goes
// on past it.
func TestStreamGivesMaxOutputAndEndsTheRunWithWhyCap(t *testing.T) {
	t.Parallel()
	c := helperCmd(t, "write", "100000", "0", "hold")
	c.MaxOutput, c.Stream = 1000, true
	w := newHeard()
	c.Stdout = w
	res, err := Run(t.Context(), c)
	if got := w.String(); !endedWith(err, WhyCap) || res.Stdout != nil || got != strings.Repeat("o", 1000) {
		t.Errorf("%v, Result.Stdout %d bytes, the writer %d bytes: want WhyCap, Result.Stdout nil, the writer the first 1000", err, len(res.Stdout), len(got))
	}
}

// TestStreamKeepsInResultAStreamWithNoWriter: under Stream with only Stdout's writer set, the
// write helper's stdout goes to the writer alone and its stderr is kept in Result as without
// Stream.
//
// What it costs when this fails: a caller who streams stdout and reads stderr from Result, to
// word an error, finds stderr lost.
func TestStreamKeepsInResultAStreamWithNoWriter(t *testing.T) {
	t.Parallel()
	c := helperCmd(t, "write", "1000", "2000", "exit")
	c.Stream = true
	w := newHeard()
	c.Stdout = w
	res, err := Run(t.Context(), c)
	if got := w.String(); err != nil || res.Code != 0 || res.Stdout != nil || got != strings.Repeat("o", 1000) || string(res.Stderr) != strings.Repeat("e", 2000) {
		t.Errorf("%v, Code %d, Result.Stdout %d bytes, Result.Stderr %d bytes, the writer %d bytes: want no error, Code 0, Result.Stdout nil, Result.Stderr 2000, the writer 1000",
			err, res.Code, len(res.Stdout), len(res.Stderr), len(got))
	}
}

// TestStreamGoesOnToTheProgramsExitPastAWriterThatFails: under Stream, a writer that fails at its
// second Write is called no more; the rest of the write helper's MiB is read and dropped, so the
// program exits by itself, Code 0, and Run's error wraps the writer's and names the stream.
//
// What it costs when this fails: a caller whose streaming writer fails, as a connection closed by
// its peer, has its program held on a pipe no one reads until the Timeout kills it, or is told
// nothing of the failure.
func TestStreamGoesOnToTheProgramsExitPastAWriterThatFails(t *testing.T) {
	t.Parallel()
	broken := errors.New("the writer is broken")
	c := helperCmd(t, "write", strconv.Itoa(1<<20), "0", "exit")
	c.Stream = true
	var calls int
	c.Stdout = writeFunc(func(p []byte) (int, error) {
		if calls++; calls == 2 {
			return 0, broken
		}
		return len(p), nil
	})
	res, err := Run(t.Context(), c)
	if !errors.Is(err, broken) || !strings.Contains(err.Error(), "of Stdout") || res.Code != 0 || res.End != EndExited || res.Stdout != nil || calls != 2 {
		t.Errorf("%v, Code %d, End %v, Result.Stdout %d bytes, %d Writes: want the writer's error naming Stdout, Code 0 by the program's exit, Result.Stdout nil, two Writes",
			err, res.Code, res.End, len(res.Stdout), calls)
	}
}

// TestStreamWaitsOnAWriterHeldPastDrainForAProgramThatExits: under Stream, the write helper writes
// 1000 bytes and exits 0, and the writer holds its first Write ten times Drain: Drain's clock stops
// while the read waits on the writer, so the run ends with Code 0 and no error, and the writer is
// given every byte. On Windows, where a pipe still being read at Drain's end is cut, a clock on
// wall time cut the pipe once the Write returned, and ended the run with WhyEscaped and Code -1.
//
// What it costs when this fails: a caller on Windows whose writer is slow at the run's end, a
// paused terminal or a full socket, has a clean exit read as an escape, and loses what the pipe
// still held, though no process held it.
func TestStreamWaitsOnAWriterHeldPastDrainForAProgramThatExits(t *testing.T) {
	t.Parallel()
	const size = 1000
	c := helperCmd(t, "write", strconv.Itoa(size), "0", "exit")
	c.Drain, c.Stream = 100*time.Millisecond, true
	var given []byte
	c.Stdout = writeFunc(func(p []byte) (int, error) {
		if given == nil {
			<-time.After(10 * c.Drain)
		}
		given = append(given, p...)
		return len(p), nil
	})
	res, err := Run(t.Context(), c)
	if err != nil || res.Code != 0 || string(given) != strings.Repeat("o", size) {
		t.Errorf("%v, Code %d, the writer given %d bytes: want no error, Code 0 and the %d bytes written", err, res.Code, len(given), size)
	}
}

// TestStreamKillsAtTheTimeoutPastAWriterThatBlocks: under Stream, a writer that blocks in its Write
// of the pid the nested helper prints of its held child holds no kill: the child ends within a
// margin of the Timeout while the Write is in flight, and Run has not returned a second past the
// child's end and the run's Grace and Drain. Released, the writer has the line, and Run returns
// with WhyDeadline alone, its whole error, no WhyEscaped beside it, and Result.Stdout nil.
//
// What it costs when this fails: a caller whose streaming writer stalls, a terminal no one reads
// or a full socket, has the program run past the Timeout it set to bound it, since under Stream
// the program waits on the writer; or Run returns with the Write in flight.
func TestStreamKillsAtTheTimeoutPastAWriterThatBlocks(t *testing.T) {
	t.Parallel()
	// The row waits out its 3 s Timeout, so it runs in the release tier and every native run, not
	// the push tier's -short run.
	if testing.Short() {
		t.Skip("release tier: waits out a 3 s Timeout")
	}
	const timeout, margin = 3 * time.Second, 10 * time.Second
	c := helperCmd(t, "nested", "hold")
	c.Timeout, c.Drain, c.Stream = timeout, time.Second, true
	var (
		mu    sync.Mutex
		given []byte
	)
	pid, release := make(chan int, 1), make(chan struct{})
	c.Stdout = writeFunc(func(p []byte) (int, error) {
		mu.Lock()
		given = append(given, p...)
		line, whole := bytes.CutSuffix(given, []byte("\n"))
		mu.Unlock()
		if n, err := strconv.Atoi(string(line)); whole && err == nil {
			pid <- n
			<-release
		}
		return len(p), nil
	})
	begun := time.Now()
	done := make(chan error, 1)
	var res Result
	go func() {
		var err error
		res, err = Run(t.Context(), c)
		done <- err
	}()
	var child int
	select {
	case child = <-pid:
	case err := <-done:
		t.Fatalf("the run ended (%v) before the writer was given the child's pid", err)
	}
	end, err := processEnd(child)
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	select {
	case err := <-end:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(timeout + margin - time.Since(begun)):
		t.Errorf("the child %d runs %s after the start, past its Timeout of %s, while the writer blocks", child, time.Since(begun), timeout)
	}
	select {
	case err := <-done:
		close(release)
		t.Fatalf("Run returned (%v) with its writer's Write in flight", err)
	case <-time.After(c.Grace + c.Drain + time.Second):
	}
	close(release)
	err = <-done
	mu.Lock()
	defer mu.Unlock()
	if want := strconv.Itoa(child) + "\n"; err == nil || err.Error() != errDeadline.Error() || res.Stdout != nil || string(given) != want {
		t.Errorf("%v, Result.Stdout %q, the writer %q: want %q alone, Result.Stdout nil, the writer %q", err, res.Stdout, given, errDeadline, want)
	}
}

// TestDrainRunsItsClockAgainOnceACopyEndsFromAPut: a drain whose clock a put of stdout's copy
// stopped, where the put then returns and the copy ends, and the drain takes the copy's end before
// the telling, runs the clock again for what was left: it runs out within wait and a margin.
//
// What it costs when this fails: a run under Stream whose drain met that order, with a pipe that a
// process that left the tree still holds, never returns, since nothing cuts that pipe.
func TestDrainRunsItsClockAgainOnceACopyEndsFromAPut(t *testing.T) {
	t.Parallel()
	const wait, margin = 50 * time.Millisecond, time.Second
	s := &streams{
		stdout: &capped{stream: true, back: make(chan struct{}, 1)},
		stderr: &capped{stream: true, back: make(chan struct{}, 1)},
	}
	d := &draining{s: s, left: wait, since: time.Now(), timer: time.NewTimer(wait)}
	defer d.timer.Stop()
	s.stdout.tell(true)
	d.clock()
	s.stdout.tell(false)
	d.copied(copied{i: 0})
	select {
	case <-d.timer.C:
	case <-time.After(wait + margin):
		t.Errorf("the clock has not run out %s past a wait of %s: stopped %v, over %v", margin, wait, d.paused, d.over)
	}
}
