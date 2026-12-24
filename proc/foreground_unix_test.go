//go:build linux || darwin

package proc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// foreStopped is the End of a Foreground program a Stop ended here: a signal it did not send itself.
// foreUnsupported is whether this system refuses a Forward, a Left or a Grace.
const (
	foreStopped     = EndSignal
	foreUnsupported = false
)

// foreControl hands w to c as its descriptor 3, and gives the number the fore helper opens it by.
func foreControl(_ *testing.T, c *process, w *os.File) string {
	c.ExtraFiles = []*os.File{w}
	return "3"
}

// foreOut gives a pipe for the fore helper's stdout, which the program it runs writes to, and its
// lines.
func foreOut(t *testing.T) (*os.File, *bufio.Scanner) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	return w, bufio.NewScanner(r)
}

// foreLeader reads the leader-of line, "leader <pid> child <pid> <line>", from out.
func foreLeader(t *testing.T, out *bufio.Scanner) (leader, child int, rest string) {
	t.Helper()
	if !out.Scan() {
		t.Fatalf("no leader line: %v", out.Err())
	}
	f := strings.SplitN(out.Text(), " ", 5)
	l, errL := strconv.Atoi(f[min(1, len(f)-1)])
	c, errC := strconv.Atoi(f[min(3, len(f)-1)])
	if len(f) != 5 || f[0] != "leader" || f[2] != "child" || errL != nil || errC != nil {
		t.Fatalf("the leader line %q", out.Text())
	}
	return l, c, f[4]
}

// ended is whether process pid has ended, given endSettle to.
func ended(t *testing.T, pid int) bool {
	t.Helper()
	end, err := processEnd(pid)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-end:
		return true
	case <-time.After(endSettle):
		return false
	}
}

// TestForegroundForwardsASignalItIsSent: with Forward SIGINT, one SIGINT sent to the process that
// called Foreground reaches the program, which counts it, writes the count and exits 0: the count is
// 1, and the run ends by that exit, code 0, with nothing left.
func TestForegroundForwardsASignalItIsSent(t *testing.T) {
	t.Parallel()
	res, n, err := foreForward(t, "int")
	if string(n) != "1" || err != nil || res.code != 0 || res.end != string(EndExited) || res.left || res.err != "<nil>" {
		t.Errorf("the count %q (%v); result %+v, want 1 and an exit 0 with nothing left", n, err, res)
	}
}

// TestForegroundsNilForwardPassesOnSIGINT: with Forward nil, the default set, one SIGINT sent to the
// process that called Foreground reaches the program, which counts 1 and exits 0.
func TestForegroundsNilForwardPassesOnSIGINT(t *testing.T) {
	t.Parallel()
	res, n, err := foreForward(t, "-")
	if string(n) != "1" || err != nil || res.code != 0 || res.end != string(EndExited) || res.err != "<nil>" {
		t.Errorf("the count %q (%v); result %+v, want 1 and an exit 0", n, err, res)
	}
}

// TestForegroundsNilForwardLeavesASignalThisProcessIgnores: with Forward nil and SIGINT ignored in the
// process that calls Foreground, as a shell's background job starts, a SIGINT sent to it is not passed
// on, and the program, which counts none in 10 s, exits 0: the ignore holds. Where PriorityLow starts,
// with SIGQUIT ignored too, the program, a shell, sends itself SIGQUIT and SIGINT, writes "alive" and
// exits 0: both ignores reach it, on macOS through the shim, a Go program, whose own start keeps
// only SIGHUP's and SIGINT's (ignoredWord).
//
// What it costs when this fails: a program a caller starts at PriorityLow on macOS, the caller
// ignoring SIGQUIT or SIGTERM, ends at a stray one the same program started at PriorityNormal lives through.
func TestForegroundsNilForwardLeavesASignalThisProcessIgnores(t *testing.T) {
	t.Parallel()
	res, n, err := foreForward(t, "ignored")
	if string(n) != "0" || err != nil || res.code != 0 || res.end != string(EndExited) || res.err != "<nil>" {
		t.Errorf("the count %q (%v); result %+v, want 0 and an exit 0", n, err, res)
	}
	if !lowHere {
		return
	}
	w, out := foreOut(t)
	lines := foreRun(t, nil, w, "0s", "0s", "ignored-low", "-", "sh", "-c", "kill -QUIT $$; kill -INT $$; echo alive")
	foreID(t, lines)
	res = foreResult(t, lines)
	_ = w.Close() // the program has ended: a program killed before it wrote reads as no line, not a wait
	if !out.Scan() || out.Text() != "alive" || res.code != 0 || res.end != string(EndExited) || res.err != "<nil>" {
		t.Errorf("a PriorityLow program sent SIGQUIT and SIGINT, both ignored by its caller: %q (%v), result %+v; want alive and an exit 0", out.Text(), out.Err(), res)
	}
}

// TestForegroundsEmptyForwardPassesOnNone: with Forward empty and not nil, a SIGINT sent to the process
// that called Foreground does not reach the program, which counts none in 10 s and exits 0.
func TestForegroundsEmptyForwardPassesOnNone(t *testing.T) {
	t.Parallel()
	res, n, err := foreForward(t, "none")
	if string(n) != "0" || err != nil || res.code != 0 || res.end != string(EndExited) || res.err != "<nil>" {
		t.Errorf("the count %q (%v); result %+v, want 0 and an exit 0", n, err, res)
	}
}

// foreForward runs the fore helper with forward and the int-count program, sends the helper one
// SIGINT once the program is ready, and gives the result, the program's count, and how reading it
// went.
func foreForward(t *testing.T, forward string) (foreLine, []byte, error) {
	t.Helper()
	count := filepath.Join(t.TempDir(), "count")
	w, out := foreOut(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, cw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	c := &process{Path: exe, Stdout: w, Stderr: w}
	c.Args = []string{exe, helperMode + "fore", foreControl(t, c, cw), "0s", "0s", forward, "-", "int-count", count, foreBinary()}
	err = startTestProcess(c)
	_ = cw.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reap(c) })
	lines := bufio.NewScanner(r)
	foreID(t, lines)
	if !out.Scan() || out.Text() != "ready" {
		t.Fatalf("the program's first line %q, %v", out.Text(), out.Err())
	}
	if err := signalPid(syscall.Kill, c.Process.Pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	res := foreResult(t, lines)
	n, err := os.ReadFile(count)
	return res, n, err
}

// TestForegroundGivesTheTreeGraceOnItsContextsEnd: a program that catches SIGTERM and holds, its
// run's context cancelled with Grace 1 s, is sent SIGTERM, which it marks, and Foreground returns 1 s
// to 3 s after the cancel, with End EndNone and the context's cause.
func TestForegroundGivesTheTreeGraceOnItsContextsEnd(t *testing.T) {
	t.Parallel()
	mark := filepath.Join(t.TempDir(), "term")
	w, out := foreOut(t)
	in, cancel, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cancel.Close() })
	lines := foreRun(t, in, w, "0s", "1s", "-", "stdin", "term-mark", mark, foreBinary())
	foreID(t, lines)
	if !out.Scan() || out.Text() != "ready" {
		t.Fatalf("the program's first line %q, %v", out.Text(), out.Err())
	}
	if _, err := io.WriteString(cancel, "cancel\n"); err != nil {
		t.Fatal(err)
	}
	_ = in.Close()
	res := foreResult(t, lines)
	_, err = os.Stat(mark)
	if err != nil || res.since < time.Second || res.since > 3*time.Second || res.end != "none" || !strings.Contains(res.err, "context canceled") {
		t.Errorf("the TERM mark: %v; result %+v, want it 1 s to 3 s after the cancel, EndNone, and the context's cause", err, res)
	}
}

// TestForegroundEndsALeftoverThatIgnoresTermOnceLeftHasPassed: a program that exits leaving a member
// of its group that ignores SIGTERM, run with Left 2 s, returns no earlier than 2 s, with Left true,
// and the member has ended.
func TestForegroundEndsALeftoverThatIgnoresTermOnceLeftHasPassed(t *testing.T) {
	t.Parallel()
	w, out := foreOut(t)
	lines := foreRun(t, nil, w, "2s", "0s", "-", "-", "leader-of", "term-ignore", foreBinary())
	foreID(t, lines)
	_, member, _ := foreLeader(t, out)
	res := foreResult(t, lines)
	if res.took < 2*time.Second || !res.left || res.err != "<nil>" || !ended(t, member) {
		t.Errorf("result %+v, want it after 2 s with Left true; or the member %d runs on", res, member)
	}
}

// TestForegroundReturnsOnceALeftoverExitsOnTerm: a member left that exits on SIGTERM, with Left
// 60 s, ends the run within 5 s, with Left true.
func TestForegroundReturnsOnceALeftoverExitsOnTerm(t *testing.T) {
	t.Parallel()
	w, out := foreOut(t)
	lines := foreRun(t, nil, w, "60s", "0s", "-", "-", "leader-of", "pid-hold")
	foreID(t, lines)
	_, member, _ := foreLeader(t, out)
	res := foreResult(t, lines)
	if res.took > 5*time.Second || !res.left || res.err != "<nil>" || !ended(t, member) {
		t.Errorf("result %+v, want it within 5 s with Left true; or the member %d runs on", res, member)
	}
}

// TestForegroundEndsAProcessThatLeftTheGroupWhileItsParentLived: a member whose child called setsid
// while the member lived, the program having exited, run with Left 2 s: the child has ended once
// Foreground returns, though no signal to the group reaches it.
func TestForegroundEndsAProcessThatLeftTheGroupWhileItsParentLived(t *testing.T) {
	t.Parallel()
	w, out := foreOut(t)
	lines := foreRun(t, nil, w, "2s", "0s", "-", "-", "leader-of", "parent-of", "hold-while", foreBinary())
	foreID(t, lines)
	_, _, rest := foreLeader(t, out)
	word, n, _ := strings.Cut(rest, " ")
	grandchild, err := strconv.Atoi(n)
	if word != "child" || err != nil {
		t.Fatalf("the member's line %q", rest)
	}
	res := foreResult(t, lines)
	if !res.left || res.err != "<nil>" || !ended(t, grandchild) {
		t.Errorf("result %+v, want Left true; or the process %d that left the group runs on", res, grandchild)
	}
}

// TestStopFromAnotherProcessReachesForegroundsLeftoversDuringTheLeftWait: while Foreground waits up
// to a Left of 30 s on a member that ignores SIGTERM, its program exited and not reaped, a Stop of
// the id Started was given, from another process, returns nil, not ErrStale; the member has ended,
// and Foreground returns well before the 30 s.
func TestStopFromAnotherProcessReachesForegroundsLeftoversDuringTheLeftWait(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "term")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	w, out := foreOut(t)
	lines := foreRun(t, nil, w, "30s", "0s", "-", "-", "leader-of", "term-fifo", fifo, foreBinary())
	id := foreID(t, lines)
	_, member, _ := foreLeader(t, out)
	// The member's line comes once Foreground has sent it the Left wait's SIGTERM.
	if term, err := os.ReadFile(fifo); string(term) != "term\n" || err != nil {
		t.Fatalf("the member's TERM line %q, %v", term, err)
	}
	if err := Stop(id); err != nil {
		t.Errorf("Stop(%s) during the Left wait = %v, want nil", id, err)
	}
	res := foreResult(t, lines)
	if !ended(t, member) || res.took > 20*time.Second || !res.left {
		t.Errorf("result %+v; or the member %d runs on", res, member)
	}
}

// TestEndTreeIDFromAnotherProcessEndsAForegroundGrandchildThatCalledSetsid: EndTreeID, from another
// process, of the id Started was given, with a grace of 1 s, ends the program and its child that
// called setsid while the program lived, and Foreground returns.
func TestEndTreeIDFromAnotherProcessEndsAForegroundGrandchildThatCalledSetsid(t *testing.T) {
	t.Parallel()
	w, out := foreOut(t)
	lines := foreRun(t, nil, w, "0s", "0s", "-", "-", "parent-of", "hold-while", foreBinary())
	id := foreID(t, lines)
	grandchild := childOf(t, out)
	end, err := EndTreeID(id, time.Second)
	if err != nil {
		t.Fatalf("EndTreeID(%s) = %v, %+v", id, err, end)
	}
	if _, ok := signalledHas(end, grandchild); !ok || !ended(t, grandchild) {
		t.Errorf("Signalled %v, want the process %d that called setsid, ended", end.Signalled, grandchild)
	}
	if res := foreResult(t, lines); res.err != "<nil>" {
		t.Errorf("result %+v", res)
	}
}

// TestForegroundsDefaultLeftAsksALeftoverToStop: with Left zero, DefaultLeft, a member left that
// exits on SIGTERM is sent it, which it marks, and the run ends within 5 s, with Left true.
func TestForegroundsDefaultLeftAsksALeftoverToStop(t *testing.T) {
	t.Parallel()
	mark := filepath.Join(t.TempDir(), "term")
	w, out := foreOut(t)
	lines := foreRun(t, nil, w, "0s", "0s", "-", "-", "leader-of", "term-exit", mark, foreBinary())
	foreID(t, lines)
	_, member, _ := foreLeader(t, out)
	res := foreResult(t, lines)
	_, err := os.Stat(mark)
	if err != nil || res.took > 5*time.Second || !res.left || res.err != "<nil>" || !ended(t, member) {
		t.Errorf("the TERM mark: %v; result %+v, want it within 5 s with Left true; or the member %d runs on", err, res, member)
	}
}

// TestForegroundsNegativeLeftEndsALeftoverAtOnce: with Left below zero, a member left that marks a
// SIGTERM is sent none, and has ended once Foreground returns, with Left true.
func TestForegroundsNegativeLeftEndsALeftoverAtOnce(t *testing.T) {
	t.Parallel()
	mark := filepath.Join(t.TempDir(), "term")
	w, out := foreOut(t)
	lines := foreRun(t, nil, w, "-1s", "0s", "-", "-", "leader-of", "term-mark", mark, foreBinary())
	foreID(t, lines)
	_, member, _ := foreLeader(t, out)
	res := foreResult(t, lines)
	_, err := os.Stat(mark)
	if !os.IsNotExist(err) || !res.left || res.err != "<nil>" || !ended(t, member) {
		t.Errorf("the TERM mark: %v, want none; result %+v, want Left true; or the member %d runs on", err, res, member)
	}
}

// foreTarget starts the helper term-ignore in a session of its own, which ignores SIGTERM, and gives
// its pid and start time, read below the proc mount it gives too.
func foreTarget(t *testing.T) (procRoot, int, uint64) {
	t.Helper()
	r, err := procOwn(procFS{dir: procMount})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.close() })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.Close() })
	c := &process{Path: exe, Args: []string{exe, helperMode + "term-ignore", foreBinary()}, Stdout: w}
	ownGroup(c)
	err = startTestProcess(c)
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reap(c) })
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "ready\n" || err != nil {
		t.Fatalf("the helper's first line %q, %v", line, err)
	}
	_, born, err := leader(r, c.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	return r, c.Process.Pid, born
}

// TestForegroundsLeftWaitEndsAtOnceOnAnEndedContext: the Left wait, given 8 s, of a tree that ignores
// SIGTERM ends well before then, with the kill at once, when the context had already ended as it
// began, and when it ends 300 ms into it.
func TestForegroundsLeftWaitEndsAtOnceOnAnEndedContext(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		after time.Duration
	}{{"ended before the wait", 0}, {"ended during the wait", 300 * time.Millisecond}} {
		r, pid, born := foreTarget(t)
		began := time.Now()
		cut := func() bool { return time.Since(began) >= c.after }
		end, err := foreRef{r: r, pid: pid, born: born, kill: syscall.Kill}.end(true, 8*time.Second, endSettle, cut)
		if took := time.Since(began); took > 4*time.Second || err != nil || len(end.Alive) != 0 {
			t.Errorf("%s: the end took %v, %v, %+v, want it under 4 s with nothing alive", c.name, took, err, end)
		}
	}
}

// unreadFor is a read of one process that fails with EMFILE the first fails times it is asked for pid,
// or each time where fails is below 0.
func unreadFor(pid, fails int) entryRead {
	return func(r procRoot, p int) (tabEntry, error) {
		if p == pid && fails != 0 {
			fails--
			return tabEntry{}, syscall.EMFILE
		}
		return processEntry(r, p)
	}
}

// TestForegroundsRelaySendsNothingToAProcessItCannotRead: a signal passed on to a tree whose leader
// cannot be read is sent to nobody, and the read's failure is its error. The control, with the read
// passing, sends it to the leader. The sender records and sends nothing.
//
// What it costs when this fails: a signal the caller passed on reaches nobody and no error says so.
func TestForegroundsRelaySendsNothingToAProcessItCannotRead(t *testing.T) {
	t.Parallel()
	r, pid, born := foreTarget(t)
	signal, all := recorded()
	ref := foreRef{r: r, pid: pid, born: born, kill: signal, read: unreadFor(pid, -1)}
	if err := ref.send(syscall.SIGINT); !errors.Is(err, syscall.EMFILE) || len(*all) != 0 {
		t.Errorf("the relay to a leader it cannot read = %v, with %v sent; want EMFILE and nothing", err, *all)
	}
	ref.read = nil
	if err := ref.send(syscall.SIGINT); err != nil || !slices.Equal(*all, []sent{{pid, syscall.SIGINT}}) {
		t.Errorf("the relay to a leader it can read = %v, with %v sent; want one SIGINT to %d", err, *all, pid)
	}
}

// TestForegroundsWaitAsksAgainAfterAProcessItCannotRead: the context's end, with no grace, of a leader
// whose first two reads fail kills it once it reads: the wait ends with the leader's exit, with no
// failed read in its error. One that never reads is not killed: the wait ends at its bound, with the
// leader not ended and the read's error. The sender drops each signal to the group, so the leader's
// own is the one that ends it.
//
// What it costs when this fails: a program Foreground was to end runs on for want of one read, or is
// left with no word of why.
func TestForegroundsWaitAsksAgainAfterAProcessItCannotRead(t *testing.T) {
	t.Parallel()
	for name, fails := range map[string]int{"read at a later try": 2, "never read": -1} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, pid, born := foreTarget(t)
			alone := func(p int, sig syscall.Signal) error {
				if p < 0 {
					return nil
				}
				return signalPid(syscall.Kill, p, sig)
			}
			ref := foreRef{r: r, pid: pid, born: born, kill: alone, ask: stillChild, read: unreadFor(pid, fails), missed: &endMissed{}}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			var cut, err error
			var ended bool
			within(t, "Foreground's wait", func() { cut, err, ended = foreWait(ctx, 0, 0, ref, nil) })
			if read := fails > 0; !errors.Is(cut, context.Canceled) || ended != read || errors.Is(err, syscall.EMFILE) == read || read && err != nil {
				t.Errorf("the wait: cut %v, error %v, ended %t; want the context's cause, ended %t, and the failed read only where it is not", cut, err, ended, read)
			}
		})
	}
}

// TestForegroundsEndsReadAgainAfterAReadOfAllProcessesFailed: where the read of all processes fails
// whole, as with no descriptor left to list them by, the wait's end is made again, and the program is
// killed by the next read that passes, with no error, as is what is left after its exit. Where each such
// read fails, the program is sent nothing: the wait ends at its bound with the read's error, once, and
// the Left end has the program in Alive, which is Left, with that error.
//
// What it costs when this fails: with no descriptor left as the context ends, the program runs on
// though the next read would have passed, and Foreground says that nothing was left.
func TestForegroundsEndsReadAgainAfterAReadOfAllProcessesFailed(t *testing.T) {
	t.Parallel()
	for name, fails := range map[string]int{"the first read fails": 1, "each read fails": -1} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, pid, born := foreTarget(t)
			table := func() func() (map[int]tabEntry, error) {
				left := fails
				return func() (map[int]tabEntry, error) {
					if left != 0 {
						left--
						return nil, errStandInEntry
					}
					return processTable(r)
				}
			}
			ref := foreRef{r: r, pid: pid, born: born, kill: syscall.Kill, ask: stillChild, table: table(), missed: &endMissed{}}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			var err error
			var ended bool
			within(t, "Foreground's wait", func() { _, err, ended = foreWait(ctx, 0, 0, ref, nil) })
			if read := fails > 0; ended != read || errors.Is(err, errStandInEntry) == read || read && err != nil {
				t.Errorf("the wait: error %v, ended %t; want ended %t, and the failed read only where it is not", err, ended, read)
			}
			if err != nil && strings.Count(err.Error(), errStandInEntry.Error()) != 1 {
				t.Errorf("the wait's error = %v, want the failed read once", err)
			}
			ref.table = table()
			end, err := ref.end(false, 0, time.Second, nil)
			if fails > 0 {
				if err != nil || len(end.Alive) != 0 {
					t.Errorf("the end after the wait = %+v, %v; want none alive and no error", end, err)
				}
				return
			}
			if !errors.Is(err, errStandInEntry) || !slices.Equal(end.Alive, []TreeProcess{{pid, born}}) || len(end.Signalled) != 0 {
				t.Errorf("the end after the wait = %+v, %v; want the program %d in Alive, the failed read, and nothing sent", end, err, pid)
			}
		})
	}
}

// TestForegroundsWaitKeepsTheLastFailedReadOfAllProcessesAlone: a wait whose program cannot be read, and
// whose every read of all processes misses one, with a count that is another each time, has the last
// end's two such reads in its error and none of an end before.
//
// What it costs when this fails: Foreground's error gains two lines each tenth of a second.
func TestForegroundsWaitKeepsTheLastFailedReadOfAllProcessesAlone(t *testing.T) {
	t.Parallel()
	r, pid, born := foreTarget(t)
	reads := 0
	table := func() (map[int]tabEntry, error) {
		tab, err := processTable(r)
		reads++
		return tab, errors.Join(err, fmt.Errorf("1 of %d processes: %w", reads, asUnread(1, errStandInEntry)))
	}
	kill := func(int, syscall.Signal) error { return nil }
	ref := foreRef{r: r, pid: pid, born: born, kill: kill, ask: stillChild, read: unreadFor(pid, -1), table: table, missed: &endMissed{}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var err error
	var ended bool
	within(t, "Foreground's wait", func() { _, err, ended = foreWait(ctx, 0, 0, ref, nil) })
	if ended || reads < 4 || err == nil {
		t.Fatalf("the wait: error %v, ended %t, after %d reads; want the program not ended, two ends or more, and an error", err, ended, reads)
	}
	if n := strings.Count(err.Error(), errStandInEntry.Error()); n != 2 {
		t.Errorf("the wait's error has %d failed reads of all processes, want the last end's 2: %v", n, err)
	}
}

// TestForegroundsWaitKeepsAFailedReadALaterEndDoesNotMake: a wait whose first end reads all processes
// but the program's child, outside its group, and whose second end reads them whole, once the program
// has exited and the child is init's, has the first end's failed read in its error. The end after it
// finds nothing left, which is Left false, and the child runs on until this test ends it by EndTree. The
// stand-in read ends the program itself, as the second end begins, so no timing decides what an end sees.
//
// What it costs when this fails: a program's child in a session of its own runs on after one failed
// read, and Foreground says neither that it was left nor that a read failed.
func TestForegroundsWaitKeepsAFailedReadALaterEndDoesNotMake(t *testing.T) {
	t.Parallel()
	parent, child, _ := parentOf(t, "hold-while")
	r, err := procOwn(procFS{dir: procMount})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.close() })
	pid := parent.Process.Pid
	root, err := processEntry(r, pid)
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	table := func() (map[int]tabEntry, error) {
		reads++
		if reads == 3 { // the first end's two are behind it
			if err := errors.Join(endTestProcess(parent), exited(pid)); err != nil {
				t.Errorf("ending the program %d: %v", pid, err)
			}
		}
		tab, err := processTable(r)
		if reads < 3 {
			delete(tab, child)
			return tab, errors.Join(err, asUnread(child, errStandInEntry))
		}
		if e, ok := tab[child]; ok {
			e.ppid = 1 // as the kernel has it, however soon after the exit this read is
			tab[child] = e
		}
		return tab, err
	}
	kill := func(int, syscall.Signal) error { return nil }
	ref := foreRef{r: r, pid: pid, born: root.born, kill: kill, ask: stillChild, table: table, missed: &endMissed{}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var ended bool
	within(t, "Foreground's wait", func() { _, err, ended = foreWait(ctx, 0, 0, ref, nil) })
	if !ended || reads < 4 || !errors.Is(err, errStandInEntry) {
		t.Errorf("the wait: error %v, ended %t, after %d reads; want the first end's failed read, the program ended, and two ends", err, ended, reads)
	}
	end, err := ref.end(false, 0, time.Second, nil)
	if err != nil || len(end.Signalled) != 0 || len(end.Alive) != 0 {
		t.Errorf("the end after the wait = %+v, %v; want nothing found and no error", end, err)
	}
	last, err := EndTree(child, 0)
	if _, sent := signalledHas(last, child); !sent || err != nil {
		t.Errorf("EndTree of the child %d = %+v, %v; want it to have run on until now", child, last, err)
	}
}

// TestForegroundsLeftEndAsksForAChildTheContextsEndCouldNotRead: the context's end, with no grace, of
// a leader that reads and whose child, outside the leader's group, does not at first: the leader is
// killed and the wait ends, and the end after it, from whose leader no read finds the child now, ends
// the child too, with no error. A child that never reads is in that end's Alive, which is Left, with
// the read's error, and was sent nothing: it runs on, until this test ends it by EndTree.
//
// What it costs when this fails: a program's child in a session of its own runs on after one failed
// read, and Foreground says that nothing was left.
func TestForegroundsLeftEndAsksForAChildTheContextsEndCouldNotRead(t *testing.T) {
	t.Parallel()
	for name, fails := range map[string]int{"the first read fails": 1, "never read": -1} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parent, child, _ := parentOf(t, "hold-while")
			r, err := procOwn(procFS{dir: procMount})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.close() })
			pid := parent.Process.Pid
			root, err := processEntry(r, pid)
			if err != nil {
				t.Fatal(err)
			}
			theirs, err := processEntry(r, child)
			if err != nil {
				t.Fatal(err)
			}
			ref := foreRef{r: r, pid: pid, born: root.born, kill: syscall.Kill, ask: stillChild, read: unreadFor(child, fails), missed: &endMissed{}}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			var ended bool
			within(t, "Foreground's wait", func() { _, err, ended = foreWait(ctx, 0, 0, ref, nil) })
			if !ended || err != nil {
				t.Fatalf("the wait: error %v, ended %t; want the program %d ended and no error", err, ended, pid)
			}
			end, err := ref.end(false, 0, time.Second, nil)
			if fails > 0 {
				if err != nil || len(end.Alive) != 0 || stillRuns(t, child, theirs.born) {
					t.Errorf("the end after the wait = %+v, %v; want the child %d ended and no error", end, err, child)
				}
				return
			}
			if !errors.Is(err, syscall.EMFILE) || !slices.Equal(end.Alive, []TreeProcess{{child, theirs.born}}) {
				t.Errorf("the end after the wait = %+v, %v; want the child %d in Alive and EMFILE", end, err, child)
			}
			last, err := EndTree(child, 0)
			if _, sent := signalledHas(last, child); !sent || err != nil {
				t.Errorf("EndTree of the child %d = %+v, %v; want it to have run on until now", child, last, err)
			}
		})
	}
}

// TestForegroundPassesOnASignalDuringTheLeftWait: a SIGINT sent to the process that called
// Foreground during the Left wait of 30 s reaches a leftover that ignores SIGTERM and exits on
// SIGINT, so the run ends well before the 30 s.
func TestForegroundPassesOnASignalDuringTheLeftWait(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "term")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	w, out := foreOut(t)
	c, lines := foreStart(t, nil, w, "30s", "0s", "-", "-", "leader-of", "int-exit", fifo, foreBinary())
	foreID(t, lines)
	_, member, _ := foreLeader(t, out)
	if term, err := os.ReadFile(fifo); string(term) != "term\n" || err != nil {
		t.Fatalf("the member's TERM line %q, %v", term, err)
	}
	if err := signalPid(syscall.Kill, c.Process.Pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	res := foreResult(t, lines)
	if res.took > 15*time.Second || !res.left || res.err != "<nil>" || !ended(t, member) {
		t.Errorf("result %+v, want it well before the 30 s with Left true; or the member %d runs on", res, member)
	}
}

// TestForegroundReturnsWhenItsEndIsRefused: a program whose every signal is refused (a stand-in kill
// that answers EPERM), its context ended once it runs, with Grace 0 and Left 1 s, is left running
// once the floor of five seconds has passed: Foreground returns within 8 s, Left true, the program in Held, and an error that names
// it. The program is then killed by this test, and reaped by Foreground's goroutine.
func TestForegroundReturnsWhenItsEndIsRefused(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	refused := func(int, syscall.Signal) error { return syscall.EPERM }
	type ran struct {
		res ForeResult
		err error
	}
	done, began := make(chan ran, 1), time.Now()
	go func() {
		res, err := foreground(ctx, Fore{Path: exe, Args: []string{helperMode + "hold-while", foreBinary()}, Forward: []os.Signal{}, Left: time.Second,
			Started: func(TreeID) error { cancel(); return nil }}, procFS{dir: procMount}, foreSeams{end: unnamedEnd{signal: refused, ask: stillChild, pause: func() {}}})
		done <- ran{res, err}
	}()
	select {
	case got := <-done:
		held := len(got.res.Held) == 1 && got.res.Held[0].Pid > 1
		if held {
			t.Cleanup(func() { _ = signalPid(syscall.Kill, got.res.Held[0].Pid, syscall.SIGKILL) })
		}
		if time.Since(began) > 8*time.Second || !got.res.Left || !held || !errors.Is(got.err, errForeUnended) {
			t.Errorf("Foreground = %+v, %v after %v, want Left true, the program in Held and errForeUnended within 8 s", got.res, got.err, time.Since(began))
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("Foreground has not returned 20 s after its context ended, its end refused")
	}
}

// TestForegroundEndsAProgramItKilledWithNoGraceAndANegativeLeft: with Grace 0 and Left below zero, a
// program the context's end kills is ended, not reported unended: the wait for its exit has a floor
// of five seconds, so the kill has time to land. Five runs, as the old zero bound raced the exit.
func TestForegroundEndsAProgramItKilledWithNoGraceAndANegativeLeft(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for run := range 5 {
		ctx, cancel := context.WithCancel(t.Context())
		res, err := Foreground(ctx, Fore{Path: exe, Args: []string{helperMode + "hold-while", foreBinary()}, Forward: []os.Signal{}, Left: -time.Second,
			Started: func(TreeID) error { cancel(); return nil }})
		cancel()
		if len(res.Held) != 0 || errors.Is(err, errForeUnended) || !errors.Is(err, context.Canceled) || res.End != EndNone {
			t.Errorf("run %d: %+v, %v; want the program ended, not held, with the context's cause", run, res, err)
		}
	}
}
