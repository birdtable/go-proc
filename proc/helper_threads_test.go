//go:build linux

package proc

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the two-threads helper names its threads by gettid, which os does not give
)

// twoThreads is the two-threads helper: it holds two threads, neither its first, and writes
// "waker " and the id of one and "waiter " and the id of the other. At a line on stdin the waker
// sleeps and wakes wakes times, the waiter waiting all the while, and it writes "woke " and wakes.
// It exits 0 at the end of stdin.
func twoThreads() int {
	tids, start, woke := make(chan int), make(chan struct{}), make(chan struct{})
	var never chan struct{} // nil: a receive from it waits for good
	lockedOffFirst(func() {
		tids <- unix.Gettid()
		<-start
		wake()
		close(woke)
		<-never
	})
	waker := <-tids
	lockedOffFirst(func() {
		tids <- unix.Gettid()
		<-never
	})
	if code := wrote(fmt.Fprintf(os.Stdout, "waker %d\nwaiter %d\n", waker, <-tids)); code != 0 {
		return code
	}
	in := bufio.NewReader(os.Stdin)
	if _, err := in.ReadString('\n'); err != nil {
		return 0 // the test ended before it asked for the wakes
	}
	close(start)
	<-woke
	if code := wrote(fmt.Fprintf(os.Stdout, "woke %d\n", wakes)); code != 0 {
		return code
	}
	_, _ = in.ReadString('\n')
	return 0
}

// twoThreaded is a two-threads helper that runs until t ends.
type twoThreaded struct {
	pid, waker, waiter int
	wake               func() // has the waker sleep and wake, and returns once it has
}

// startTwoThreads starts a two-threads helper, and gives it once it has named its threads.
func startTwoThreads(t *testing.T) twoThreaded {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := &process{Path: exe, Args: []string{exe, helperMode + "two-threads"}, Stderr: os.Stderr}
	in, errIn := child.StdinPipe()
	out, errOut := child.StdoutPipe()
	if err := errors.Join(errIn, errOut); err != nil {
		t.Fatal(err)
	}
	if err := startTestProcess(child); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		_ = endTestProcess(child) // the helper may be gone already
		_ = child.Wait()          // a helper killed exits with the signal's error
	})
	r := bufio.NewReader(out)
	named := lines(t, r, 2)
	waker, errR := strconv.Atoi(named["waker"])
	waiter, errT := strconv.Atoi(named["waiter"])
	if err := errors.Join(errR, errT); err != nil {
		t.Fatalf("the helper's threads %q: %v", named, err)
	}
	return twoThreaded{pid: child.Process.Pid, waker: waker, waiter: waiter, wake: func() {
		t.Helper()
		if _, err := in.Write([]byte("wake\n")); err != nil {
			t.Fatal(err)
		}
		if got := lines(t, r, 1); got["woke"] != strconv.Itoa(wakes) {
			t.Fatalf("the helper wrote %q, want woke %d", got, wakes)
		}
	}}
}
