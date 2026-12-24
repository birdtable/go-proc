//go:build windows

package proc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the rows open and wait on the processes a start made, by the calls Windows makes them with
)

// breakawayModes runs the helper modes of the Breakaway rows, and says whether mode is one:
//
//   - leave-by <leaves> <p> <pipe>: starts pipe-nested <pipe> hold by Start with
//     Detached.Breakaway leaves and Priority p, then a holding helper that does not ask to leave,
//     writes "id " and the tree's id and "child " and the holder's pid, each line ended by a newline,
//     and exits 0 once its stdin ends.
//   - asks: starts a holding helper by detachWith with Breakaway, and writes "refused " and which
//     job refused it, "own", "outer", "other" or "none", then "stages " and each startStage reached,
//     by commas, or "-", then "left " and how many of the processes those stages named still run,
//     each line ended by a newline.
//   - asks-held: asks, whose process puts itself in a job that allows no breakaway once the leader
//     is made, so Windows refuses the second process: "refused unasked" is an error that wraps
//     that refusal, ERROR_ACCESS_DENIED, and not ErrNoBreakaway.
//   - asks-dark: asks, whose handle of the second process loses the right to read it once that process
//     is made (darken), so Windows refuses to say whether a job holds it: "refused unasked" again.
//   - run-asks <mode> <args>: runs mode with args by Run with AllowBreakaway, and writes what it wrote.
//   - leads <binary> <mode> <args>: runs mode, one of these, with args in this process, writes "done ",
//     its code, a space, whether it is a mode, and a newline, then, where the code is 0, holds while
//     holdWhile of binary does: the leader of a tree, which keeps the tree's id live. Where it is not, it
//     exits with it, so a test that reads its lines comes to their end, and says what the mode wrote.
//   - beside <pipe> <mode> <args>: starts pipe-nested <pipe> hold, which does not ask to leave, then runs
//     mode, one of these, with args in this process.
//   - fore-asks <allows> <early> <mode> <args>: runs mode with args by Foreground with AllowBreakaway
//     allows, its leftovers ended at once, on this helper's own stdout and stderr, and does what each line
//     of this helper's stdin says: "free" lets the start go on, which where early is true is held once
//     the program is resumed, before its guard is lifted; "end" ends the program's stdin; "cut" ends the
//     run's context. Once Foreground has returned it ends the context, writes "result " and the run's End,
//     or "none", and a newline, and holds until its stdin ends, so nothing but Foreground has ended what
//     the test finds ended until then. A program that exits with another code than 0 is this helper's
//     error at once. The end of its stdin does all three.
//   - outside <pipe> <test> <binary>: runs the test named test in a test binary of its own, for a
//     row that needs a caller in no job (outside).
func breakawayModes(mode string, args []string) (int, bool) {
	switch {
	case mode == "leave-by" && len(args) == 3:
		return leaveBy(args[0] == "true", args[1], args[2]), true
	case (mode == "asks" || mode == "asks-held" || mode == "asks-dark") && len(args) == 0:
		return asks(mode), true
	case mode == "run-asks" && len(args) > 0:
		return runAsks(args), true
	case mode == "leads" && len(args) > 1:
		code, ok := breakawayModes(args[1], args[2:])
		if said := wrote(fmt.Fprintf(os.Stdout, "done %d %t\n", code, ok)); code != 0 || said != 0 {
			return max(code, said), true
		}
		return holdWhile(args[0]), true
	case mode == "beside" && len(args) > 1:
		if _, err := helping("pipe-nested", args[0], "hold"); err != nil {
			return wrote(0, err), true
		}
		return breakawayModes(args[1], args[2:])
	case mode == "fore-asks" && len(args) > 2:
		return foreAsks(args[0] == "true", args[1] == "true", args[2:]), true
	case mode == "outside" && len(args) == 3:
		return runOutside(args[0], args[1], args[2]), true
	}
	return 0, false
}

// leaveBy is the leave-by helper.
func leaveBy(leaves bool, priority, pipe string) int {
	p, err := strconv.Atoi(priority)
	if err != nil {
		return wrote(0, err)
	}
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	tree, err := Start(Detached{Path: exe, Args: []string{helperMode + "pipe-nested", pipe, "hold"}, Priority: Priority(p), Breakaway: leaves})
	if err != nil {
		return wrote(0, err)
	}
	child, err := helping("hold")
	if err != nil {
		return wrote(0, errors.Join(err, Stop(tree.ID)))
	}
	if code := wrote(fmt.Fprintf(os.Stdout, "id %s\nchild %d\n", tree.ID, child.Process.Pid)); code != 0 {
		return code
	}
	_, err = io.Copy(io.Discard, os.Stdin)
	return wrote(0, err)
}

// holdSelf puts this process in a job of its own that allows no breakaway, and ends nothing.
func holdSelf() error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("CreateJobObject: %w", err)
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		return fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	return nil
}

// darken takes from this process the right to read process pid by the handle CreateProcess gave it: that
// handle is closed, and one that can only end the process and wait on it is put at its value, which its
// Leader goes on using. It is told from os's own handle of pid, which only reads and waits, by the right
// to set the process's class, set here to what it is.
func darken(pid int) error {
	self := windows.CurrentProcess()
	for v := windows.Handle(4); v < handleSpan; v += 4 {
		if of, err := windows.GetProcessId(v); err != nil || int(of) != pid {
			continue
		}
		class, err := windows.GetPriorityClass(v)
		if err != nil || windows.SetPriorityClass(v, class) != nil {
			continue
		}
		var less windows.Handle
		if err := windows.DuplicateHandle(self, v, self, &less, windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, 0); err != nil {
			return fmt.Errorf("a lesser handle of process %d: %w", pid, err)
		}
		if err := windows.CloseHandle(v); err != nil {
			return fmt.Errorf("closing the handle of process %d: %w", pid, err)
		}
		// Windows gives a new handle a free value: each one taken is kept until v comes.
		for made := less; made != v; {
			if made > handleSpan {
				return fmt.Errorf("no new handle of process %d came at %#x", pid, v)
			}
			if err := windows.DuplicateHandle(self, less, self, &made, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
				return fmt.Errorf("a handle of process %d at %#x: %w", pid, v, err)
			}
		}
		return nil // the ones kept are closed as this helper exits
	}
	return fmt.Errorf("no handle here has every right to process %d", pid)
}

// asks is the helper mode asks, asks-held or asks-dark.
func asks(mode string) int {
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	cmd := exec.Command(exe, helperMode+"hold") //nolint:gosec,noctx // the test binary itself, as a helper; the start is to be refused
	cmd.Env = Bare()
	var stages []string
	var made []windows.Handle
	var opened error
	tree, err := detachWith(cmd, Detached{Breakaway: true}, func(s startStage, pid int) {
		stages = append(stages, string(s))
		h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
		if err != nil {
			opened = errors.Join(opened, fmt.Errorf("opening process %d at %s: %w", pid, s, err))
			return
		}
		made = append(made, h) // open until this helper exits, so the pid stays its process's own
		switch {
		case mode == "asks-held" && s == stageGuarded:
			opened = errors.Join(opened, holdSelf())
		case mode == "asks-dark" && s == stageAsked:
			opened = errors.Join(opened, darken(pid))
		}
	})
	left := 0
	for _, h := range made {
		event, err := windows.WaitForSingleObject(h, 0)
		if opened = errors.Join(opened, err); event != windows.WAIT_OBJECT_0 {
			left++
		}
	}
	by := "other"
	switch {
	case err == nil:
		by, opened = "none", errors.Join(opened, Stop(tree.ID))
	case errors.Is(err, ErrNoBreakaway) && errors.Is(err, errOwnJobHolds):
		by = "own"
	case errors.Is(err, ErrNoBreakaway) && errors.Is(err, errOuterJobHolds):
		by = "outer"
	case mode != "asks" && !errors.Is(err, ErrNoBreakaway) && errors.Is(err, windows.ERROR_ACCESS_DENIED):
		by = "unasked"
	}
	if by == "other" || opened != nil {
		return wrote(0, errors.Join(err, opened))
	}
	if len(stages) == 0 {
		stages = []string{"-"}
	}
	return wrote(fmt.Fprintf(os.Stdout, "refused %s\nstages %s\nleft %d\n", by, strings.Join(stages, ","), left))
}

// runAsks is the run-asks helper of args, a mode and its own.
func runAsks(args []string) int {
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	res, err := Run(context.Background(), Cmd{Path: exe, Args: append([]string{helperMode + args[0]}, args[1:]...), Env: Bare("GORACE"), Timeout: longEnough, MaxOutput: 1 << 20, Drain: drainWait, AllowBreakaway: true})
	if err != nil || res.Code != 0 {
		return wrote(0, fmt.Errorf("the %s helper exited %d (%w): %s", args[0], res.Code, err, res.Stderr))
	}
	return wrote(os.Stdout.Write(res.Stdout))
}

// foreAsks is the fore-asks helper of args, a mode and its own.
func foreAsks(allows, early bool, args []string) int {
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	stdin, end, err := pipe()
	if err != nil {
		return wrote(0, err)
	}
	said := bufio.NewScanner(os.Stdin)
	os.Stdin = stdin // the program's: Foreground hands on this process's own
	ctx, cut := context.WithCancel(context.Background())
	defer cut()
	free, over := make(chan struct{}, 1), make(chan struct{})
	go func() {
		defer close(over)
		for said.Scan() {
			switch said.Text() {
			case "free":
				free <- struct{}{}
			case "end":
				_ = end.Close() // the one at this helper's end is then a second
			case "cut":
				cut()
			}
		}
		_ = end.Close()
		cut()
	}()
	by := foreBy()
	if early {
		by.at = func(s startStage, _ int) {
			if s != stageResumed {
				return
			}
			select {
			case <-free:
			case <-over:
			}
		}
	}
	res, err := foreground(ctx, Fore{Path: exe, Args: append([]string{helperMode + args[0]}, args[1:]...), Env: Bare("GORACE"), Left: -1, AllowBreakaway: allows}, procFS{dir: procMount}, by)
	how := string(res.End)
	switch {
	case errors.Is(err, context.Canceled) && res.End == EndNone:
		how = "none"
	case err != nil || res.Code != 0:
		return wrote(0, fmt.Errorf("the %s helper exited %d (%w)", args[0], res.Code, err))
	}
	cut()
	if code := wrote(fmt.Fprintf(os.Stdout, "result %s\n", how)); code != 0 {
		return code
	}
	<-over
	return 0
}

// A test binary run outside every job: the argument that tells it so, how long its tests may take,
// and how long the helper that runs it lets it live.
const (
	outsideMark = "go-proc-outside"
	outsideTest = 4 * time.Minute
	outsideLife = 5 * time.Minute
)

// setting is what a test binary run outside every job is given of the one that asked for it.
type setting struct {
	Dir string
	Env []string
}

// outside is whether the test runs in a test binary that is in no job, and so may go on. A hosted
// runner holds its steps in a job that allows no breakaway, so no process started from there, by any
// flag, is out of it. Asked there, or on any other machine, outside has the system's own service make
// the outside helper, by WMI's Win32_Process.Create, whose processes are the service's and not this
// one's; that helper runs this test again in a binary of its own. outside then fails the test unless
// that binary ran it and it passed, logs what it wrote, and gives false.
//
// In that binary outside first reads that it is in no job, and fails the test where it is in one: a
// row that needs a caller outside every job is never skipped. The binary ends its test at
// outsideTest, the helper ends the binary at outsideLife or as the asking binary ends, and then
// exits itself.
func outside(t *testing.T) bool {
	t.Helper()
	if slices.Contains(os.Args, outsideMark) {
		if in, err := inAnyJob(windows.CurrentProcess()); err != nil || in {
			t.Fatalf("the test binary made outside every job is in one: %t, %v", in, err)
		}
		return true
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	given, err := json.Marshal(setting{Dir: dir, Env: os.Environ()})
	if err != nil {
		t.Fatal(err)
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	w := watching(t)
	ask := exec.CommandContext(t.Context(), system+`\WindowsPowerShell\v1.0\powershell.exe`, "-NoProfile", "-NonInteractive", "-Command", //nolint:gosec // the system's own program, by its whole path
		`$r = Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{CommandLine=$env:OUTSIDE_LINE}; "made $($r.ReturnValue)"`)
	ask.Env = append(os.Environ(), fmt.Sprintf(`OUTSIDE_LINE="%s" %soutside "%s" %s %d`, exe, helperMode, w.name, t.Name(), os.Getpid()))
	if out, err := combinedOutput(ask); err != nil || strings.TrimSpace(string(out)) != "made 0" {
		t.Fatalf("asking WMI for a process outside every job: %v, %q, want it made", err, out)
	}
	var said strings.Builder
	code := "none"
	within(t, "the test run outside every job", func() {
		if err := w.connect(); err != nil {
			t.Error(err)
			return
		}
		if _, err := w.f.Write(append(given, '\n')); err != nil {
			t.Error(err)
			return
		}
		for r := bufio.NewReader(w.f); code == "none"; {
			line, err := r.ReadString('\n')
			if c, ok := strings.CutPrefix(line, "exit "); ok {
				code = strings.TrimSpace(c)
				continue
			}
			_, _ = said.WriteString("| " + line) // a strings.Builder's write returns no error
			if err != nil {
				t.Errorf("reading what the test run outside every job wrote: %v", err)
				return
			}
		}
	})
	t.Logf("outside every job, exit %s:\n%s", code, said.String())
	if code != "0" || !strings.Contains(said.String(), "| --- PASS: "+t.Name()+" ") {
		t.Errorf("the test run outside every job exited %s, want 0 and the test passed", code)
	}
	return false
}

// runOutside is the outside helper: it reads a setting from the pipe, runs test in it, with the
// binary's output to the pipe, and writes "exit " and the binary's exit code and a newline there.
func runOutside(pipe, test, binary string) int {
	f, err := os.OpenFile(pipe, os.O_RDWR, 0)
	if err != nil {
		return wrote(0, err)
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadBytes('\n')
	if err != nil {
		return wrote(0, err)
	}
	var given setting
	if err := json.Unmarshal(line, &given); err != nil {
		return wrote(0, err)
	}
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	pid, err := strconv.Atoi(binary)
	if err != nil {
		return wrote(0, err)
	}
	asker, err := processEnd(pid)
	if err != nil {
		return wrote(0, err)
	}
	ctx, end := context.WithTimeout(context.Background(), outsideLife)
	defer end()
	go func() {
		<-asker
		end()
	}()
	run := exec.CommandContext(ctx, exe, "-test.run=^"+test+"$", "-test.v", "-test.timeout="+outsideTest.String(), outsideMark) //nolint:gosec // the test binary itself
	run.Dir, run.Env, run.Stdout, run.Stderr = given.Dir, given.Env, f, f
	if err = startTestProcess(run); err == nil {
		err = run.Wait()
	}
	if run.ProcessState == nil {
		_, _ = fmt.Fprintf(f, "%v\n", err) // the exit line below fails the test whether or not this one is read
		return wrote(fmt.Fprintln(f, "exit unstarted"))
	}
	return wrote(fmt.Fprintf(f, "exit %d\n", run.ProcessState.ExitCode()))
}
