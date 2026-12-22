//go:build linux || darwin

package sandbox

import (
	"bufio"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// selfPath is the test binary by its real path, which RunHolding holds a program by.
func selfPath(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		t.Fatal(err)
	}
	return self
}

// behind is the argv of the actor's act with each of calls set round it, the first outermost: the
// actor as it is, the open control, with none. Each caller's report is report and its place.
func behind(self, report string, calls []string, act ...string) []string {
	argv := slices.Concat([]string{self, signalsActor}, act)
	for i, call := range slices.Backward(calls) {
		argv = slices.Concat([]string{self, signalsCaller, call, report + strconv.Itoa(i)}, argv)
	}
	return argv
}

// ranBehind runs the actor's act behind calls, and returns its exit, or the exit of the caller whose
// program did not run, and what each wrote.
func ranBehind(t *testing.T, calls []string, act ...string) (int, string) {
	t.Helper()
	// By its real path: a link on it is ErrUsage where RunHolding holds its folder.
	report := filepath.Join(realTemp(t), "report")
	code, said := started(t, os.Environ(), behind(selfPath(t), report, calls, act...))
	for i := range calls {
		if why, err := os.ReadFile(report + strconv.Itoa(i)); err == nil {
			said += "\n" + calls[i] + ": " + string(why)
		}
	}
	return code, strings.TrimSpace(said)
}

// beside starts the actor behind a RunSignals of its own, waiting, and returns its pid once it
// runs there. It ends at the test's end, when its stdin is closed.
func beside(t *testing.T) int {
	t.Helper()
	in, hold, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	said, says, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	argv := behind(selfPath(t), filepath.Join(t.TempDir(), "report"), []string{callSignals}, "waits")
	p, err := os.StartProcess(argv[0], argv, &os.ProcAttr{Env: os.Environ(), Files: []*os.File{in, says, says}}) //nolint:forbidigo // a row starts the test binary itself, as the process a caller sets the block on
	if err = errors.Join(err, in.Close(), says.Close()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := hold.Close(); err != nil {
			t.Error(err)
		}
		if st, err := p.Wait(); err != nil || !st.Success() {
			t.Errorf("the program beside ended with %v, %v", st, err)
		}
		_ = said.Close()
	})
	line, err := bufio.NewReader(said).ReadString('\n')
	if err != nil {
		t.Fatalf("the program beside did not start: %q, %v", line, err)
	}
	pid, err := onePid(line)
	if err != nil || pid != p.Pid {
		t.Fatalf("the program beside says it is %q, %v; want %d, the caller's own pid, since the block execs in place", line, err, p.Pid)
	}
	return pid
}

// TestBehindRunSignalsASignalReachesNoProcessOutside: signal 0, which asks the kernel for the right
// to signal and delivers nothing, is EPERM from a program behind RunSignals to this test's process,
// and to a program behind another RunSignals beside it. With no block each is allowed, the control.
// Only signal 0 is sent outside, and never to a pid below 2.
//
// It goes red on macOS when the profile's deny clause is dropped, and, for the program beside, when
// its allow clause names no target; on Linux when the ruleset leaves the signal scope out.
//
// What it costs when this fails: a test suite run behind the block ends the processes of the
// person's machine by a wrong number.
func TestBehindRunSignalsASignalReachesNoProcessOutside(t *testing.T) {
	t.Parallel()
	ran := 0
	for claim, pid := range map[string]int{"this test's process": os.Getpid(), "a program behind a RunSignals beside it": beside(t)} {
		ran++
		if code, said := ranBehind(t, nil, "signal0", strconv.Itoa(pid)); code != 0 {
			t.Errorf("%s, with no block: exit %d: %s; want it allowed, or the row proves nothing", claim, code, said)
		}
		if code, said := ranBehind(t, []string{callSignals}, "signal0", strconv.Itoa(pid)); code != actDenied {
			t.Errorf("%s, behind the block: exit %d: %s; want exit %d, EPERM", claim, code, said, actDenied)
		}
	}
	if ran != 2 {
		t.Fatalf("ran %d targets, want 2", ran)
	}
}

// TestBehindRunSignalsAProgramEndsItsOwnChildAndAGrandchildInItsOwnSession: a program behind
// RunSignals sends SIGKILL to a grandchild that leads a session of its own, by its pid, and then to
// a child, and each is seen killed by its parent. With no block the same holds, the control. Every
// process signalled is one the program started, and is not yet reaped when it is.
//
// It goes red on macOS when the profile's allow clause is dropped. On Linux no small change turns
// it red: Landlock's scope lets a process signal its own domain by itself, and the block has no
// rule of its own for it.
//
// What it costs when this fails: a test suite behind the block cannot end what it starts, and
// leaves it running.
func TestBehindRunSignalsAProgramEndsItsOwnChildAndAGrandchildInItsOwnSession(t *testing.T) {
	t.Parallel()
	for claim, calls := range map[string][]string{"with no block": nil, "behind the block": {callSignals}} {
		if code, said := ranBehind(t, calls, "ends"); code != 0 || !strings.HasSuffix(said, "ended both") {
			t.Errorf("%s: exit %d: %s; want both ended", claim, code, said)
		}
	}
}

// TestRunSignalsInsideRunSignalsStartsItsProgram: a program behind RunSignals calls RunSignals
// itself, and the inner program runs, and is refused signal 0 to this test's process as the outer
// one is.
//
// It goes red on macOS when the profile's deny differs from call to call. On Linux no small change
// turns it red: a Landlock domain nests in another by itself.
//
// What it costs when this fails: a tool that confines its tests cannot run behind a caller that
// confined it.
func TestRunSignalsInsideRunSignalsStartsItsProgram(t *testing.T) {
	t.Parallel()
	twice := []string{callSignals, callSignals}
	wrote := filepath.Join(t.TempDir(), "wrote")
	if code, said := ranBehind(t, twice, "writes", wrote); code != 0 {
		t.Errorf("the inner program: exit %d: %s; want it run", code, said)
	}
	if _, err := os.Stat(wrote); err != nil {
		t.Errorf("the inner program left no file: %v", err)
	}
	if code, said := ranBehind(t, twice, "signal0", strconv.Itoa(os.Getpid())); code != actDenied {
		t.Errorf("signal 0 to this test's process from the inner program: exit %d: %s; want exit %d, EPERM", code, said, actDenied)
	}
}

// TestBehindRunSignalsLoopbackAndTheFilesAreAsWithout: a program behind RunSignals dials a listener
// of this test's on loopback, reads what it sends, writes it to a file and reads it back, as it does
// with no block.
//
// It goes red when RunSignals sets Run's profile on macOS, or loads Run's filter on Linux.
//
// What it costs when this fails: a test suite that needs loopback fails behind a block that says it
// closes signals alone.
func TestBehindRunSignalsLoopbackAndTheFilesAreAsWithout(t *testing.T) {
	t.Parallel()
	const greeting = "sent over loopback"
	addr := greeter(t, greeting)
	for claim, calls := range map[string][]string{"with no block": nil, "behind the block": {callSignals}} {
		file := filepath.Join(t.TempDir(), "kept")
		code, said := ranBehind(t, calls, "reaches", addr, file)
		if got, err := os.ReadFile(file); code != 0 || said != greeting || err != nil || string(got) != greeting {
			t.Errorf("%s: exit %d: %q, and the file holds %q, %v; want %q in both", claim, code, said, got, err, greeting)
		}
	}
}

// greeter is the address of a loopback listener of the test's that sends greeting to each that
// dials it, and hangs up.
func greeter(t *testing.T, greeting string) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan struct{})
	go func() {
		defer close(served)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte(greeting))
			_ = c.Close()
		}
	}()
	t.Cleanup(func() {
		_ = l.Close()
		<-served
	})
	return l.Addr().String()
}

// TestRunSignalsHandsOnEachDescriptorAndStreamAsItsMarkSays: the program behind RunSignals reads a
// descriptor above stderr its caller left without close-on-exec, does not have one its caller
// marked, reads its stdin, a TCP socket, which Run refuses, and writes to its stderr, but not where
// the caller marked stderr close-on-exec.
//
// It goes red when RunSignals calls streams, or when its macOS start closes every descriptor by
// default or hands the streams on whatever their marks.
//
// What it costs when this fails: a test runner loses the pipe or the socket it handed its program,
// or a descriptor the caller kept for itself reaches a program it does not trust with it.
func TestRunSignalsHandsOnEachDescriptorAndStreamAsItsMarkSays(t *testing.T) {
	t.Parallel()
	const greeting = "sent by a socket"
	addr := greeter(t, greeting)
	for call, byStderr := range map[string]bool{callHandsOn: true, callMarkedErr: false} {
		report := filepath.Join(t.TempDir(), "report")
		// The caller makes its descriptors of its own report's name, which behind gives as report0.
		if err := os.WriteFile(report+"0.in", []byte("held by the caller\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		tcp, ok := c.(*net.TCPConn)
		if !ok {
			t.Fatalf("a TCP dial gave %T", c)
		}
		in, err := tcp.File()
		if err != nil {
			t.Fatal(err)
		}
		code, said := startedOn(t, in, os.Environ(), behind(selfPath(t), report, []string{call}, "descriptors"))
		if err := errors.Join(in.Close(), c.Close()); err != nil {
			t.Error(err)
		}
		why, err := os.ReadFile(report + "0")
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: the program did not run: %s, %v", call, why, err)
		}
		if want := "kept: held by the caller; marked: gone; stdin: " + greeting; code != 0 || !strings.Contains(said, want) {
			t.Errorf("%s: exit %d: %q; want %q", call, code, said, want)
		}
		if got := strings.Contains(said, "by stderr"); got != byStderr {
			t.Errorf("%s: what the program wrote to stderr arrived: %t, want %t: %q", call, got, byStderr, said)
		}
	}
}

// TestCheckSignalsSaysYesWhereRunSignalsRunsAProgram: on this system, which gives the block as the
// tests need, CheckSignals is nil with Signals alone true, and RunSignals runs its program.
//
// It goes red when CheckSignals leaves the field false.
//
// What it costs when this fails: a caller asks first, is told no or told nothing is closed, and
// runs its tests with the signals open.
func TestCheckSignalsSaysYesWhereRunSignalsRunsAProgram(t *testing.T) {
	t.Parallel()
	if b, err := CheckSignals(); err != nil || b != (Block{Signals: true}) {
		t.Errorf("CheckSignals: Block %+v, %v; want Signals alone true", b, err)
	}
	wrote := filepath.Join(t.TempDir(), "wrote")
	code, said := ranBehind(t, []string{callSignals}, "writes", wrote)
	if _, err := os.Stat(wrote); code != 0 || err != nil {
		t.Errorf("RunSignals: exit %d: %s, and its program's file: %v; want it run", code, said, err)
	}
}
