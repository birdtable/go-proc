package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: a process's nice is read by getpriority, which package os does not name
	"testing"
)

// ownPriority is this process's nice, which macOS keeps per process.
func ownPriority() (int, error) {
	p, err := syscall.Getpriority(syscall.PRIO_PROCESS, 0)
	if err != nil {
		return 0, fmt.Errorf("getpriority: %w", err)
	}
	return p, nil
}

// TestTheShimNeverStartsALowProgramItCouldNotLower: the shim, handed an argv Run writes for a
// PriorityLow start, calls no exec, not even the one of no path, where its nice cannot be read,
// cannot be set or reads back other than set, where its ids are not its real ones, or where its
// mode word is not one Run writes; it reports to the descriptor after the program's, which Run
// reads, but for a mode word it cannot read, which goes to stderr. A nice it lowered as asked goes
// on to the exec, with the nice set to lowNice of its own.
//
// What it costs when this fails: a shim whose setpriority failed starts the program at the
// caller's priority, the one thing PriorityLow promises it does not; its failure reads as the
// program's exit 127 on stderr; or any argv[0] of the mark with a mode word it does not know
// starts a program.
func TestTheShimNeverStartsALowProgramItCouldNotLower(t *testing.T) {
	t.Parallel()
	failed := syscall.EPERM
	for name, r := range map[string]struct {
		mode           string
		setID          bool
		getErr, setErr error
		readsBack      int
		report         int
		execs          int
	}{
		"the read fails":      {mode: modeLow, getErr: failed, report: 5},
		"the set fails":       {mode: modeLow, setErr: failed, report: 5},
		"it reads back wrong": {mode: modeLow, readsBack: 1, report: 5},
		"set ids":             {mode: modeLow, setID: true, report: 2},
		"set ids, disclaimed": {mode: modeDisclaim + modeLow, setID: true, report: 2},
		"no mode":             {mode: "", report: 2},
		"another mode":        {mode: "x", report: 2},
		"the modes reversed":  {mode: modeLow + modeDisclaim, report: 2},
		"lowered":             {mode: modeLow, report: 5, execs: 1},
	} {
		nice := 3
		n := niceFake{get: func(int, int) (int, error) {
			return nice, r.getErr
		}, set: func(_, _, prio int) error {
			if r.setErr == nil {
				nice = prio + r.readsBack
			}
			return r.setErr
		}}
		execs := 0
		report, err := disclaimShim(func(string, []string, []string) error {
			execs++
			return syscall.EPERM
		}, n.nice(), r.setID, []string{r.mode, "5", "1", "/bin/echo"})
		if err == nil || report != r.report || execs != r.execs {
			t.Errorf("%s: %v, to %d, %d execs; want an error to %d and %d execs", name, err, report, execs, r.report, r.execs)
		}
		if r.execs == 1 && nice != lowNice(3) {
			t.Errorf("%s: the shim's nice is %d, want %d", name, nice, lowNice(3))
		}
	}
}

// niceFake is a test's getpriority and setpriority for the shim.
type niceFake struct {
	get func(which, who int) (int, error)
	set func(which, who, prio int) error
}

// nice is the fake as the shim takes it.
func (f niceFake) nice() nice { return nice(f) }

// TestALowStartTheShimCouldNotMakeIsAStartErrorNotTheProgramsExit: a PriorityLow run of a Path the
// shim cannot exec returns an error that wraps ErrRefused and ErrNotHeld and holds the shim's
// reason, with Code -1 and nothing on stdout or stderr, where the same run at PriorityNormal with
// Disclaim ends with code 127, as a shell's does; and startAt, handed a start that writes a reason
// on the descriptor after the program's and exits, gives that reason as its error and leaves no
// process unwaited for, while one that writes nothing and exits is a start.
//
// What it costs when this fails: a shim that could not lower its nice or start the program reads as
// a program that ran and exited 127, so a caller retries or blames the program; or a shim that
// failed is left unreaped.
func TestALowStartTheShimCouldNotMakeIsAStartErrorNotTheProgramsExit(t *testing.T) {
	t.Parallel()
	notExec := filepath.Join(t.TempDir(), "not-a-program")
	if err := os.WriteFile(notExec, []byte("nothing to run\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := helperCmd(t, "argv")
	c.Path, c.Priority = notExec, PriorityLow
	res, err := Run(t.Context(), c)
	if !errors.Is(err, ErrNotHeld) || !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "the shim's start of the program failed") || res.Code != -1 || len(res.Stdout)+len(res.Stderr) != 0 {
		t.Errorf("a PriorityLow Path the shim cannot exec: %v, Code %d, stdout %q, stderr %q; want a start error wrapping ErrNotHeld with the shim's reason", err, res.Code, res.Stdout, res.Stderr)
	}

	for script, want := range map[string]string{"printf 'it failed' >&3; exit 127": "it failed", "exit 0": ""} {
		cmd := exec.Command("/bin/sh", "-c", script) //nolint:noctx,gosec // G204: one of the test's two scripts, in a shell the test waits for at once
		err := startAt(cmd, PriorityLow, cmd.Start)
		if want == "" {
			if err != nil {
				t.Errorf("a start that reports nothing: %v, want none", err)
			}
			if err := cmd.Wait(); err != nil {
				t.Errorf("waiting for the start that reported nothing: %v", err)
			}
			continue
		}
		if !errors.Is(err, ErrNotHeld) || !strings.Contains(fmtErr(err), want) || cmd.ProcessState == nil || len(cmd.ExtraFiles) != 0 {
			t.Errorf("a start that reports %q: %v, waited for %v, ExtraFiles %d; want the report as an error wrapping ErrNotHeld, the shell waited for, and ExtraFiles as they were", want, err, cmd.ProcessState != nil, len(cmd.ExtraFiles))
		}
	}
}

// fmtErr is err's text, or "" for nil.
func fmtErr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
