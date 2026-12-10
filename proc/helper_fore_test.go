//go:build linux || darwin || windows

package proc

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// foreModes runs the helper modes of Foreground's rows, and says whether mode and args are one:
//
//   - fore <control> <left> <grace> <forward> <cancel> <mode> <args...>: runs Foreground of the helper <mode>
//     <args...> with Left and Grace the durations given, Forward SIGINT where forward is "int", an
//     empty Forward where it is "none" (SIGINT then ignored here), a nil one where it is "-", and a
//     nil one with SIGINT ignored here before the call where it is "ignored", that with SIGQUIT
//     ignored too and Priority PriorityLow where it is "ignored-low", and
//     its context cancelled once a line comes on its stdin where cancel is "stdin"; the program is
//     /bin/sh with <args...> where <mode> is "sh"; writes "id <id>"
//     once Started is called and a result line once Foreground returns (foreLine), each to the
//     descriptor or handle numbered <control> (foreControl), which the program it runs is not handed;
//   - same-out <file>: writes "same" to <file>.same where its stdout is the file <file>, and "other"
//     where not, then 3 MiB to its stdout;
//   - int-count <file> <binary>: catches SIGINT, writes "ready", and at the first SIGINT counts the
//     SIGINTs of the next 200 ms with it, writes the count to <file> and exits 0; with none in 10 s it
//     writes 0 and exits 0; it ends with process <binary>;
//   - term-mark <file> <binary>: catches SIGTERM, writes "ready", and at each SIGTERM writes <file>,
//     holding while process <binary> lives;
//   - term-exit <file> <binary>: catches SIGTERM, writes "ready", and at the first SIGTERM writes
//     <file> and exits 0; it ends with process <binary>;
//   - int-exit <fifo> <binary>: catches SIGTERM and SIGINT, writes "ready", at the first SIGTERM writes
//     "term" to the FIFO <fifo> and holds on, and at a SIGINT exits 0; it ends with process <binary>;
//   - term-fifo <fifo> <binary>: catches SIGTERM, writes "ready", and at the first SIGTERM writes
//     "term" to the FIFO <fifo>, holding while process <binary> lives;
//   - leader-of <mode> <args...>: starts the helper <mode> <args...> in its own process group, reads
//     the first line it writes, writes "leader <its own pid> child <the child's pid> <that line>",
//     and exits 0, leaving the child;
//   - fore-priority <p> <from>: sets its own priority to from where it is not "-" (setOwnPriority),
//     runs the helper priority through Foreground at Priority p, on this helper's own stdout, and
//     exits 0 where it ran and exited 0.
func foreModes(mode string, args []string) (int, bool) {
	switch {
	case mode == "fore" && len(args) >= 6:
		return foreHelper(args[0], args[1:5], args[5:]), true
	case mode == "same-out" && len(args) == 1:
		return sameOut(args[0]), true
	case mode == "int-count" && len(args) == 2:
		return intCount(args[0], args[1]), true
	case mode == "term-mark" && len(args) == 2:
		return termMark(args[0], args[1]), true
	case mode == "term-fifo" && len(args) == 2:
		return termFifo(args[0], args[1]), true
	case mode == "term-exit" && len(args) == 2:
		return termExit(args[0], args[1]), true
	case mode == "int-exit" && len(args) == 2:
		return intExit(args[0], args[1]), true
	case mode == "leader-of" && len(args) >= 1:
		return leaderOf(args), true
	case mode == "fore-priority" && len(args) == 2:
		return forePriority(args[0], args[1]), true
	}
	return 0, false
}

// foreHelper is the fore helper: control, then its left, grace, forward and cancel, then the child's
// mode and arguments.
func foreHelper(control string, opts, child []string) int {
	n, err := strconv.ParseUint(control, 10, 64)
	if err != nil {
		return 2
	}
	ctl := os.NewFile(uintptr(n), "control")
	left, grace, forward, cancel := opts[0], opts[1], opts[2], opts[3]
	l, errL := time.ParseDuration(left)
	g, errG := time.ParseDuration(grace)
	exe, err := os.Executable()
	if errL != nil || errG != nil || err != nil {
		return 2
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var cut atomic.Int64
	if cancel == "stdin" {
		go func() {
			if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err == nil {
				cut.Store(time.Now().UnixNano())
				stop()
			}
		}()
	}
	f := Fore{Path: exe, Args: append([]string{helperMode + child[0]}, child[1:]...), Left: l, Grace: g,
		Started: func(id TreeID) error {
			_, err := fmt.Fprintf(ctl, "id %s\n", id)
			return err
		}}
	if child[0] == "sh" {
		f.Path, f.Args = "/bin/sh", child[1:]
	}
	switch forward {
	case "int":
		f.Forward = []os.Signal{os.Interrupt}
	case "ignored":
		// A nil Forward, with SIGINT ignored here before the call, as a shell's background job starts.
		signal.Ignore(os.Interrupt)
	case "ignored-low":
		// As "ignored", with SIGQUIT too, which a Go program does not keep ignored, and on macOS
		// through the shim, which is one.
		signal.Ignore(os.Interrupt, syscall.SIGQUIT)
		f.Priority = PriorityLow
	case "none":
		// No signal is passed on, and a SIGINT the test sends here must not end this helper.
		f.Forward = []os.Signal{}
		signal.Ignore(os.Interrupt)
	}
	began := time.Now()
	res, err := Foreground(ctx, f)
	since := time.Duration(0)
	if at := cut.Load(); at != 0 {
		since = time.Since(time.Unix(0, at))
	}
	end := string(res.End)
	if end == "" {
		end = "none"
	}
	return wrote(fmt.Fprintf(ctl, "result %d %s %t %d %d %v\n", res.Code, end, res.Left, time.Since(began), since, err))
}

// forePriority is the fore-priority helper of p and from.
func forePriority(p, from string) int {
	n, err := strconv.Atoi(p)
	if err != nil {
		return wrote(0, err)
	}
	if from != "-" {
		class, err := strconv.Atoi(from)
		if err == nil {
			err = setOwnPriority(class)
		}
		if err != nil {
			return wrote(0, err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	res, err := Foreground(context.Background(), Fore{Path: exe, Args: []string{helperMode + "priority"}, Env: Bare("GORACE"), Priority: Priority(n)})
	if err == nil && res.Code != 0 {
		err = fmt.Errorf("the priority helper exited %d, ended %s", res.Code, res.End)
	}
	return wrote(0, err)
}

// sameOut is the same-out helper.
func sameOut(file string) int {
	mine, errM := os.Stdout.Stat()
	named, errN := os.Stat(file)
	same := "other"
	if errM == nil && errN == nil && os.SameFile(mine, named) {
		same = "same"
	}
	if err := os.WriteFile(file+".same", []byte(same), 0o600); err != nil {
		return wrote(0, err)
	}
	return wrote(os.Stdout.Write(bytes.Repeat([]byte("o"), 3<<20)))
}

// intCount is the int-count helper.
func intCount(file, binary string) int {
	sigs := make(chan os.Signal, 64)
	signal.Notify(sigs, os.Interrupt)
	if code := wrote(fmt.Fprintln(os.Stdout, "ready")); code != 0 {
		return code
	}
	pid, err := strconv.Atoi(binary)
	if err != nil {
		return 2
	}
	end, err := processEnd(pid)
	if err != nil {
		return wrote(0, err)
	}
	n := 1
	select {
	case <-sigs:
	case <-end:
		return 0
	case <-time.After(10 * time.Second):
		return wrote(0, os.WriteFile(file, []byte("0"), 0o600))
	}
	for after := time.After(200 * time.Millisecond); ; {
		select {
		case <-sigs:
			n++
		case <-after:
			return wrote(0, os.WriteFile(file, []byte(strconv.Itoa(n)), 0o600))
		}
	}
}

// termMark is the term-mark helper.
func termMark(file, binary string) int {
	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, syscall.SIGTERM)
	if code := wrote(fmt.Fprintln(os.Stdout, "ready")); code != 0 {
		return code
	}
	go func() {
		for range sigs {
			_ = os.WriteFile(file, []byte("term"), 0o600)
		}
	}()
	return holdWhile(binary)
}

// leaderOf is the leader-of helper.
func leaderOf(args []string) int {
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		return wrote(0, err)
	}
	child := &process{Path: exe, Args: append([]string{exe, helperMode + args[0]}, args[1:]...), Stdout: w, Stderr: os.Stderr}
	err = startTestProcess(child)
	_ = w.Close()
	if err != nil {
		return wrote(0, err)
	}
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		return wrote(0, err)
	}
	return wrote(fmt.Fprintf(os.Stdout, "leader %d child %d %s", os.Getpid(), child.Process.Pid, line))
}

// foreLine is the fore helper's result line: Foreground's Code, End ("none" for EndNone) and Left,
// how long it took, how long after the context's cancel it returned (0 for none), and its error.
type foreLine struct {
	code        int
	end         string
	left        bool
	took, since time.Duration
	err         string
}

// foreRun starts the fore helper with args, its stdin and stdout given (stdout its stderr too), and
// gives its control lines; the helper is waited for at the test's end.
func foreRun(t *testing.T, stdin io.Reader, out *os.File, args ...string) *bufio.Scanner {
	t.Helper()
	_, lines := foreStart(t, stdin, out, args...)
	return lines
}

// foreStart is foreRun, and gives the helper too.
func foreStart(t *testing.T, stdin io.Reader, out *os.File, args ...string) (*process, *bufio.Scanner) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	c := &process{Path: exe, Stdin: stdin, Stdout: out, Stderr: out}
	c.Args = append([]string{exe, helperMode + "fore", foreControl(t, c, w)}, args...)
	err = startTestProcess(c)
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reap(c) })
	return c, bufio.NewScanner(r)
}

// foreID reads the line "id <id>" from lines.
func foreID(t *testing.T, lines *bufio.Scanner) TreeID {
	t.Helper()
	if !lines.Scan() || !strings.HasPrefix(lines.Text(), "id ") {
		t.Fatalf("no id line: %q, %v", lines.Text(), lines.Err())
	}
	return TreeID(strings.TrimPrefix(lines.Text(), "id "))
}

// foreResult reads the result line from lines.
func foreResult(t *testing.T, lines *bufio.Scanner) foreLine {
	t.Helper()
	if !lines.Scan() {
		t.Fatalf("no result line: %v", lines.Err())
	}
	f := strings.SplitN(lines.Text(), " ", 7)
	if len(f) != 7 || f[0] != "result" {
		t.Fatalf("the result line %q", lines.Text())
	}
	code, errC := strconv.Atoi(f[1])
	took, errT := strconv.ParseInt(f[4], 10, 64)
	since, errS := strconv.ParseInt(f[5], 10, 64)
	if errC != nil || errT != nil || errS != nil {
		t.Fatalf("the result line %q", lines.Text())
	}
	return foreLine{code: code, end: f[2], left: f[3] == "true", took: time.Duration(took), since: time.Duration(since), err: f[6]}
}

// foreBinary is this test binary's pid, which a holding helper lives while.
func foreBinary() string { return strconv.Itoa(os.Getpid()) }

// termFifo is the term-fifo helper.
func termFifo(fifo, binary string) int {
	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, syscall.SIGTERM)
	if code := wrote(fmt.Fprintln(os.Stdout, "ready")); code != 0 {
		return code
	}
	go func() {
		<-sigs
		if f, err := os.OpenFile(fifo, os.O_WRONLY, 0); err == nil {
			_, _ = fmt.Fprintln(f, "term")
			_ = f.Close()
		}
	}()
	return holdWhile(binary)
}

// termExit is the term-exit helper.
func termExit(file, binary string) int {
	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, syscall.SIGTERM)
	if code := wrote(fmt.Fprintln(os.Stdout, "ready")); code != 0 {
		return code
	}
	pid, err := strconv.Atoi(binary)
	if err != nil {
		return 2
	}
	end, err := processEnd(pid)
	if err != nil {
		return wrote(0, err)
	}
	select {
	case <-sigs:
		return wrote(0, os.WriteFile(file, []byte("term"), 0o600))
	case <-end:
		return 0
	}
}

// intExit is the int-exit helper.
func intExit(fifo, binary string) int {
	terms, ints := make(chan os.Signal, 8), make(chan os.Signal, 8)
	signal.Notify(terms, syscall.SIGTERM)
	signal.Notify(ints, os.Interrupt)
	if code := wrote(fmt.Fprintln(os.Stdout, "ready")); code != 0 {
		return code
	}
	pid, err := strconv.Atoi(binary)
	if err != nil {
		return 2
	}
	end, err := processEnd(pid)
	if err != nil {
		return wrote(0, err)
	}
	marked := false
	for {
		select {
		case <-terms:
			if !marked {
				marked = true
				if f, err := os.OpenFile(fifo, os.O_WRONLY, 0); err == nil {
					_, _ = fmt.Fprintln(f, "term")
					_ = f.Close()
				}
			}
		case <-ints:
			return 0
		case <-end:
			return 0
		}
	}
}
