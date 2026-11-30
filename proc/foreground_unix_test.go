//go:build linux || darwin

package proc

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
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
// on, and the program, which counts none in 10 s, exits 0: the ignore holds.
func TestForegroundsNilForwardLeavesASignalThisProcessIgnores(t *testing.T) {
	t.Parallel()
	res, n, err := foreForward(t, "ignored")
	if string(n) != "0" || err != nil || res.code != 0 || res.end != string(EndExited) || res.err != "<nil>" {
		t.Errorf("the count %q (%v); result %+v, want 0 and an exit 0", n, err, res)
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
	t.Cleanup(func() { _ = c.Wait() })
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
