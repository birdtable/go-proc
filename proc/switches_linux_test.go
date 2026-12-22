package proc

import (
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the row names the thread that ends by gettid, which os does not give
)

// TestStatusSwitchesReadsBothLinesAndRefusesAStatusMissingOne: statusSwitches gives the two counts
// of a status that has both lines, in either order among the others; a status missing either line,
// or with a count that is not a number, is an error with two zeros, never a 0 for the missing one.
//
// What it costs when this fails: a thread whose status lacks a line, on a kernel that does not print
// it, reads as one that never switched, and the process's sum is short by it.
func TestStatusSwitchesReadsBothLinesAndRefusesAStatusMissingOne(t *testing.T) {
	t.Parallel()
	const both = "Name:\tx\nnonvoluntary_ctxt_switches:\t7\nState:\tS (sleeping)\nvoluntary_ctxt_switches:\t1234\n"
	if v, n, err := statusSwitches(both); err != nil || v != 1234 || n != 7 {
		t.Errorf("statusSwitches(both lines) = %d, %d, %v, want 1234, 7 and no error", v, n, err)
	}
	for name, status := range map[string]string{
		"no voluntary":    "Name:\tx\nnonvoluntary_ctxt_switches:\t7\n",
		"no nonvoluntary": "Name:\tx\nvoluntary_ctxt_switches:\t7\n",
		"none":            "Name:\tx\n",
		"not a number":    strings.Replace(both, "1234", "12a4", 1),
		"negative":        strings.Replace(both, "1234", "-1", 1),
	} {
		if v, n, err := statusSwitches(status); err == nil || v != 0 || n != 0 {
			t.Errorf("statusSwitches(%s) = %d, %d, %v, want 0, 0 and an error", name, v, n, err)
		}
	}
}

// splitRead is whether SwitchesOf reads Voluntary and Involuntary here: Linux counts each.
const splitRead = true

// TestOwnSwitchesReadsGetrusageAndRefusesAnErrorOrANegativeCount: ownSwitches gives getrusage's
// ru_nvcsw and ru_nivcsw as Voluntary and Involuntary, all three figures read and Total their sum,
// and asks for RUSAGE_SELF. A getrusage that fails, or gives either count negative, is an error with
// a zero Switches, never a count.
//
// What it costs when this fails: a caller reads a failed read, or a count past what a 32-bit long
// holds, as a process that never switched, or as a fall from its last read.
func TestOwnSwitchesReadsGetrusageAndRefusesAnErrorOrANegativeCount(t *testing.T) {
	t.Parallel()
	// gives is a getrusage that fills ru by set, a literal of each count so that it fits a 32-bit
	// system's int32 and a 64-bit one's int64, and gives err.
	gives := func(set func(ru *unix.Rusage), err error) func(int, *unix.Rusage) error {
		return func(who int, ru *unix.Rusage) error {
			if who != unix.RUSAGE_SELF {
				return errors.New("not RUSAGE_SELF")
			}
			set(ru)
			return err
		}
	}
	counts := func(ru *unix.Rusage) { ru.Nvcsw, ru.Nivcsw = 1234, 7 }
	want := Switches{Voluntary: 1234, VoluntaryRead: true, Involuntary: 7, InvoluntaryRead: true, Total: 1241, TotalRead: true}
	if s, err := ownSwitches(gives(counts, nil)); err != nil || s != want {
		t.Errorf("ownSwitches(1234 voluntary, 7 involuntary) = %+v, %v, want %+v and no error", s, err, want)
	}
	for name, get := range map[string]func(int, *unix.Rusage) error{
		"an error":             gives(counts, unix.EINVAL),
		"negative voluntary":   gives(func(ru *unix.Rusage) { ru.Nvcsw, ru.Nivcsw = -1, 7 }, nil),
		"negative involuntary": gives(func(ru *unix.Rusage) { ru.Nvcsw, ru.Nivcsw = 1234, -1 }, nil),
	} {
		if s, err := ownSwitches(get); err == nil || s != (Switches{}) {
			t.Errorf("ownSwitches(%s) = %+v, %v, want a zero Switches and an error", name, s, err)
		}
	}
}

// threadEndReads is the most times threadEnded reads /proc/self/task for a thread that has ended,
// a millisecond's wait apart.
const threadEndReads = 10_000

// TestSwitchesOfThisProcessKeepsTheSwitchesOfAThreadThatEnded: a goroutine locks its thread, which
// sleeps and wakes wakes times, and SwitchesOf of this process is read. The goroutine then ends still
// locked, so Go ends the thread with it, and once /proc/self/task no longer lists the thread
// SwitchesOf is read again. Neither read is an error, and no figure of the second is below the
// first's: Linux keeps an ended thread's switches in its process's own totals, which getrusage gives
// a process for itself.
//
// What it costs when this fails: a caller that reads its own switches as a count that only rises,
// as a budget over a window does, reads a thread's end as a fall, and a window's rise as less work
// than was done, or as a wrapped figure.
func TestSwitchesOfThisProcessKeepsTheSwitchesOfAThreadThatEnded(t *testing.T) {
	t.Parallel()
	tids, end := make(chan int), make(chan struct{})
	lockedOffFirst(func() {
		wake()
		tids <- unix.Gettid()
		<-end
	})
	tid := <-tids
	before, err := SwitchesOf(os.Getpid())
	close(end)
	if err != nil {
		t.Fatalf("SwitchesOf(this process) with thread %d alive = %+v, %v, want no error", tid, before, err)
	}
	threadEnded(t, tid)
	after, err := SwitchesOf(os.Getpid())
	if err != nil || after.Voluntary < before.Voluntary || after.Involuntary < before.Involuntary || after.Total < before.Total {
		t.Errorf("SwitchesOf(this process) = %+v, %v after thread %d ended, %+v before, want no figure lower and no error", after, err, tid, before)
	}
}

// lockedOffFirst runs body on a new goroutine locked to a thread other than the process's first,
// and the goroutine ends still locked, so Go ends that thread with it. Go never ends the first
// thread, whose id is the pid, but parks it: a goroutine that lands there holds it, locked, while
// body runs on another, so body cannot land there too.
func lockedOffFirst(body func()) {
	go func() {
		// No UnlockOSThread off the first thread: see above.
		runtime.LockOSThread()
		if unix.Gettid() != os.Getpid() {
			body()
			return
		}
		defer runtime.UnlockOSThread()
		done := make(chan struct{})
		lockedOffFirst(func() {
			defer close(done)
			body()
		})
		<-done
	}()
}

// threadEnded returns once /proc/self/task no longer lists thread tid of this process, and fails t
// if it still does after threadEndReads reads.
func threadEnded(t *testing.T, tid int) {
	t.Helper()
	task := "/proc/self/task/" + strconv.Itoa(tid)
	for range threadEndReads {
		_, err := os.Stat(task)
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			t.Fatalf("reading %s: %v", task, err)
		}
		<-time.After(time.Millisecond)
	}
	t.Fatalf("thread %d of this process is still listed after %d reads of %s", tid, threadEndReads, task)
}

// sleeping is whether pid's first thread, the only one of the child it is asked of, is in the sleep a
// wait puts it in, state S of its status: not running or waiting for a processor, R, nor waiting for a
// page of its program, D.
func sleeping(t *testing.T, pid int) bool {
	t.Helper()
	status, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(status), "\nState:\tS")
}
