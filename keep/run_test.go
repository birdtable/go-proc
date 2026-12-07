package keep

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// call is a helper child's line on its connection: its item's key and its pid.
type call struct {
	key string
	pid int
}

// phone listens for the helper children's calls, on this host's loopback alone, and gives each on
// calls; the listener and every connection are closed at the test's end, which ends each helper.
func phone(t *testing.T) (addr string, calls <-chan call) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan call, 64)
	var mu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
			go func() {
				line, err := bufio.NewReader(c).ReadString('\n')
				key, pid, ok := strings.Cut(strings.TrimSpace(line), " ")
				n, perr := strconv.Atoi(pid)
				if err != nil || !ok || perr != nil {
					return
				}
				out <- call{key: key, pid: n}
			}()
		}
	}()
	return ln.Addr().String(), out
}

// ends is what Ended was given, by key, and each key as it was given on endc, while endc has room:
// a key past a full endc is kept in errs alone, so an Ended that keep calls again and again after a
// test has stopped reading never blocks Keep, and the test's failure is printed, not timed out.
type ends struct {
	mu   sync.Mutex
	errs map[string][]error
	endc chan string
}

// newEnds is an empty ends.
func newEnds() *ends { return &ends{errs: map[string][]error{}, endc: make(chan string, 64)} }

// ended is a Set's Ended.
func (e *ends) ended(key string, err error) {
	e.mu.Lock()
	e.errs[key] = append(e.errs[key], err)
	e.mu.Unlock()
	select {
	case e.endc <- key:
	default:
	}
}

// of is a copy of key's ends so far.
func (e *ends) of(key string) []error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]error(nil), e.errs[key]...)
}

// heldCmd is a Set's Cmd: the helper, which calls addr with its item's key and holds.
func heldCmd(t *testing.T, addr string) func(Item[int]) proc.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	return func(it Item[int]) proc.Cmd {
		return proc.Cmd{Path: exe, Args: []string{helperHold, addr, it.Key}, Dir: dir, Env: proc.Bare("GORACE"), Timeout: 10 * time.Minute, MaxOutput: 1 << 20}
	}
}

// running runs Keep with s until stop is called, which ends its ctx and gives what Keep returned.
func running(t *testing.T, s Set[int]) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Keep(ctx, s) }()
	stopped := false
	stop = func() error {
		cancel()
		if stopped {
			return nil
		}
		stopped = true
		return <-done
	}
	t.Cleanup(func() { _ = stop() })
	return stop
}

// TestASecondChildSurvivesAFirstChildsKill: with a and b's helpers both up, a's program is killed
// from outside its run, and its end is given to Ended as Exited; a is started again, and b's
// program, started once, runs on: at Keep's end b has one end alone, by its ctx.
//
// What it costs when this fails: one program's crash takes down every program kept beside it.
func TestASecondChildSurvivesAFirstChildsKill(t *testing.T) {
	t.Parallel()
	addr, calls := phone(t)
	got := newEnds()
	stop := running(t, Set[int]{
		Items: func() ([]Item[int], error) { return []Item[int]{{Key: "a"}, {Key: "b"}}, nil },
		Every: time.Hour, Cmd: heldCmd(t, addr), Ended: got.ended,
	})
	up := map[string]int{}
	for len(up) < 2 {
		select {
		case c := <-calls:
			up[c.key] = c.pid
		case key := <-got.endc:
			t.Fatalf("%s ended before a and b were up: %v", key, got.of(key))
		}
	}
	p, err := os.FindProcess(up["a"])
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		t.Fatalf("killing a's program: %v", err)
	}
	if key := <-got.endc; key != "a" {
		t.Fatalf("after a's kill, %s ended first: %v", key, got.of(key))
	}
	if aEnd := got.of("a"); !errors.As(aEnd[0], new(Exited)) {
		t.Errorf("a's end by its kill: %v, want Exited", aEnd[0])
	}
	select {
	case c := <-calls:
		if c.key != "a" {
			t.Fatalf("after a's kill, %s was started again, want a", c.key)
		}
	case key := <-got.endc:
		t.Fatalf("after a's kill, %s ended before a was started again: %v", key, got.of(key))
	}
	if err := stop(); err != nil {
		t.Errorf("Keep gave %v at its ctx's end, want nil", err)
	}
	if b := got.of("b"); len(b) != 1 || !cancelledBy(b[0], context.Canceled) {
		t.Errorf("b's ends: %v, want one, by Keep's ctx, at Keep's end", b)
	}
}

// TestWhenCtxEndsKeepEndsEveryChildAndWaitsForThem: with a and b's helpers up, Keep's ctx ends, and
// by the time Keep returns nil each child's run has returned and its end has been given to Ended,
// matching proc's WhyCancelled and the ctx's cause.
//
// What it costs when this fails: a program kept outlives the process that kept it, or the caller
// tears down what a program still uses while it runs.
func TestWhenCtxEndsKeepEndsEveryChildAndWaitsForThem(t *testing.T) {
	t.Parallel()
	addr, calls := phone(t)
	got := newEnds()
	stop := running(t, Set[int]{
		Items: func() ([]Item[int], error) { return []Item[int]{{Key: "a"}, {Key: "b"}}, nil },
		Every: time.Hour, Cmd: heldCmd(t, addr), Ended: got.ended,
	})
	for range 2 {
		select {
		case <-calls:
		case key := <-got.endc:
			t.Fatalf("%s ended before a and b were up: %v", key, got.of(key))
		}
	}
	if err := stop(); err != nil {
		t.Errorf("Keep gave %v at its ctx's end, want nil", err)
	}
	for _, key := range []string{"a", "b"} {
		if e := got.of(key); len(e) != 1 || !cancelledBy(e[0], context.Canceled) {
			t.Errorf("%s's ends once Keep returned: %v, want one, by Keep's ctx", key, e)
		}
	}
}

// TestAChildWithAGraceThisSystemCannotHoldRunsAndIsEnded: a Cmd with a Grace of an hour and no
// Terminal runs on every system, its helper up, and is ended when its item leaves the list, its end
// matching ErrLeft and WhyCancelled and no refusal. On Windows, where proc holds no Grace for a run
// without Terminal, it is run with Grace 0 and ended at once; on Linux and macOS the helper exits on
// the stop signal.
//
// What it costs when this fails: on Windows every child with a Grace and no Terminal is refused,
// and keep runs none of them.
func TestAChildWithAGraceThisSystemCannotHoldRunsAndIsEnded(t *testing.T) {
	t.Parallel()
	addr, calls := phone(t)
	got := newEnds()
	var listed atomic.Bool
	listed.Store(true)
	cmd := heldCmd(t, addr)
	stop := running(t, Set[int]{
		Items: func() ([]Item[int], error) {
			if listed.Load() {
				return []Item[int]{{Key: "a"}}, nil
			}
			return nil, nil
		},
		Every: 50 * time.Millisecond,
		Cmd: func(it Item[int]) proc.Cmd {
			c := cmd(it)
			c.Grace = time.Hour
			return c
		},
		Ended: got.ended,
	})
	select {
	case <-calls:
	case key := <-got.endc:
		t.Fatalf("a Cmd with a Grace and no Terminal ended before its helper was up: %v", got.of(key))
	}
	listed.Store(false)
	<-got.endc
	if e := got.of("a"); len(e) != 1 || !cancelledBy(e[0], ErrLeft) || errors.Is(e[0], proc.ErrRefused) {
		t.Errorf("a's end once it left the list: %v, want one, matching ErrLeft and WhyCancelled, and no refusal", e)
	}
	if err := stop(); err != nil {
		t.Errorf("Keep gave %v at its ctx's end, want nil", err)
	}
}
