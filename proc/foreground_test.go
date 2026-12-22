//go:build linux || darwin || windows

package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// TestForegroundHandsOnThisProcesssOwnStdout: a program Foreground runs, whose caller's stdout is a
// file, has that very file as its stdout (os.SameFile), with no pipe between, and all 3 MiB it
// writes there are in the file once Foreground returns, with no cap.
func TestForegroundHandsOnThisProcesssOwnStdout(t *testing.T) {
	t.Parallel()
	name := filepath.Join(t.TempDir(), "out")
	out, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.Close() })
	lines := foreRun(t, nil, out, "0s", "0s", "-", "-", "same-out", name)
	foreID(t, lines)
	res := foreResult(t, lines)
	same, errS := os.ReadFile(name + ".same")
	held, errH := os.ReadFile(name)
	if res.code != 0 || res.end != string(EndExited) || res.err != "<nil>" || errS != nil || string(same) != "same" || errH != nil || len(held) != 3<<20 {
		t.Errorf("result %+v; the program's stdout %q (%v); the file holds %d bytes (%v), want 3 MiB", res, same, errS, len(held), errH)
	}
}

// TestForegroundsStartedIDStopsTheProgramFromAnotherProcess: the id Started is given, Stopped from
// another process while the program holds, ends it, and Foreground returns with the end the program
// had: by a signal it did not send itself on Unix, by the job's end, an exit with code 1, on
// Windows.
func TestForegroundsStartedIDStopsTheProgramFromAnotherProcess(t *testing.T) {
	t.Parallel()
	lines := foreRun(t, nil, nil, "0s", "0s", "-", "-", "hold-while", foreBinary())
	id := foreID(t, lines)
	if err := Stop(id); err != nil {
		t.Fatalf("Stop(%s) = %v", id, err)
	}
	res := foreResult(t, lines)
	want := string(foreStopped)
	if res.end != want || res.err != "<nil>" {
		t.Errorf("result %+v, want End %s and no error", res, want)
	}
}

// TestForegroundRefusesWhatItCannotHold: a negative Grace, a NUL in Path, and a bare name are refused
// before anything starts, and on Unix so is a Forward signal no process catches; on Windows a Forward
// or a Grace is refused as unsupported. A negative Left is no refusal: it ends leftovers at once. What
// each names exits at once with these Args, so one that is not refused ends, and its line says so.
func TestForegroundRefusesWhatItCannotHold(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	unsupported := foreUnsupported
	for _, c := range []struct {
		name string
		f    Fore
		want error
	}{
		{"a negative Grace", Fore{Path: exe, Grace: -time.Second}, errForeNegative},
		{"a NUL in Path", Fore{Path: exe + "\x00"}, errNUL},
		{"a bare name", Fore{Path: "go"}, ErrRefused},
		{"a Grace", Fore{Path: exe, Grace: time.Second}, nil},
		{"a Forward of SIGKILL", Fore{Path: exe, Forward: []os.Signal{os.Kill}}, errForeSignal},
		{"a Priority none of the package's", Fore{Path: exe, Priority: PriorityReset + 1}, errPriority},
		{"PriorityReset, a detached tree's alone", Fore{Path: exe, Priority: PriorityReset}, errPriority},
	} {
		if c.want == nil && !unsupported {
			continue
		}
		want := c.want
		if unsupported && (c.f.Grace > 0 || len(c.f.Forward) > 0) {
			want = errors.ErrUnsupported
		}
		c.f.Args = []string{helperMode + "write", "0", "0", "exit"}
		res, err := Foreground(context.Background(), c.f)
		if !errors.Is(err, want) || !errors.Is(err, ErrRefused) || res.End != EndNone || res.Code != -1 {
			t.Errorf("%s: %+v, %v, want a refusal matching %v and ErrRefused", c.name, res, err, want)
		}
	}
}

// TestForePriorityLowStartsTheProgramAndItsChildBelowTheCaller: a Foreground with Fore.Priority
// PriorityLow gives its program, and the child the program starts, the priority below the caller's
// that the value says, read back by each from inside (getpriority, GetPriorityClass), as a run's
// (TestPriorityLowStartsTheProgramAndItsChildBelowTheCaller), on macOS through the same shim; the
// same Foreground with PriorityNormal gives both the caller's own.
//
// What it costs when this fails: a job a person starts in the foreground, asking it to yield, a
// build or a test run, takes the machine at their shell's priority, or its children do, while the
// rest of the machine waits; or one they did not ask to lower is lowered.
func TestForePriorityLowStartsTheProgramAndItsChildBelowTheCaller(t *testing.T) {
	t.Parallel()
	caller, err := ownPriority()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []Priority{PriorityNormal, PriorityLow} {
		res, err := Run(t.Context(), helperCmd(t, "fore-priority", strconv.Itoa(int(p)), "-"))
		want := caller
		if p == PriorityLow {
			want = lowPriority(caller)
		}
		if line := fmt.Sprintf("self %d\nchild %d\n", want, want); err != nil || res.Code != 0 || string(res.Stdout) != line {
			t.Errorf("a Foreground at %d from a caller at %d: %v, Code %d, stdout %q, stderr %q; want %q", p, caller, err, res.Code, res.Stdout, res.Stderr, line)
		}
	}
}

// TestForegroundStartsNothingOnAnEndedContext: a context already ended at the call starts nothing,
// as Run starts nothing: Started is never called, the program writes no file, and the error is the
// context's, with End EndNone and Code -1.
func TestForegroundStartsNothingOnAnEndedContext(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "ran")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	started := false
	res, err := Foreground(ctx, Fore{Path: exe, Args: []string{helperMode + "touch", file}, Forward: []os.Signal{},
		Started: func(TreeID) error { started = true; return nil }})
	_, statErr := os.Stat(file)
	if !errors.Is(err, context.Canceled) || started || !os.IsNotExist(statErr) || res.End != EndNone || res.Code != -1 {
		t.Errorf("%+v, %v; Started called %v; the file: %v; want context.Canceled, nothing started and no file", res, err, started, statErr)
	}
}
