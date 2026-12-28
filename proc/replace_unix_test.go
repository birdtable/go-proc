//go:build linux || darwin

package proc

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// replaceBound is the Timeout of a run whose helper calls Replace: a call that waits for good ends the
// run here, and not at longEnough.
const replaceBound = time.Minute

// replaceSaid is what the helper of mode wrote to stdout, itself and the program it was replaced by; a
// run that fails or exits with a code other than 0 fails the test.
func replaceSaid(t *testing.T, mode string, args ...string) string {
	t.Helper()
	c := helperCmd(t, mode, args...)
	c.Env = append(c.Env, "PROC_PARENT_ONLY=marker")
	c.Timeout = replaceBound
	res, err := Run(t.Context(), c)
	if err != nil || res.Code != 0 {
		t.Fatalf("%s %q: %v, Code %d, stdout %q, stderr %q", mode, args, err, res.Code, res.Stdout, res.Stderr)
	}
	return string(res.Stdout)
}

// TestReplaceKeepsTheProcessAndGivesTheArgsAndEnvironmentAsked: the program Replace makes of a process
// has that process's pid, its path and then exactly the arguments given, an empty one and one a shell
// would read among them, and exactly the environment given: Bare's for a nil one and none for an
// empty one, never a variable of the process's own, and the last of two of one name.
//
// What it costs when this fails: a launcher that is to become its program stays beside it, so what ends
// the launcher leaves the program running; or the program is handed the launcher's secrets, or another
// argument than the caller wrote.
func TestReplaceKeepsTheProcessAndGivesTheArgsAndEnvironmentAsked(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := slices.Concat([]string{exe, helperMode + "replaced-say"}, replacedArgs())
	for _, row := range []struct {
		environ string
		want    []string
	}{
		{"nil", Bare()},
		{"empty", []string{}},
		{"twice", append(Bare("GORACE"), "PROC_ONCE=once", "PROC_TWICE=last")},
	} {
		got := replaceSaid(t, "replace-say", row.environ)
		line, _, _ := strings.Cut(got, "\n")
		pid, err := strconv.Atoi(strings.TrimPrefix(line, "from "))
		if err != nil {
			t.Fatalf("with the environ %s: %q, want the helper's pid first: %v", row.environ, got, err)
		}
		if want := fmt.Sprintf("from %d\npid %d\nargs %q\nenv %q\n", pid, pid, args, row.want); got != want {
			t.Errorf("with the environ %s: %q, want %q", row.environ, got, want)
		}
	}
}

// TestAProgramReplacedInAfterNarrowUmaskByKeepsTheMaskAndSoDoesItsChild: a process started from one whose
// mask is 0022 narrows its own by 077 and replaces itself: the new program has 0077, and so has a child
// it starts, while the process that started it has 0022 still.
//
// What it costs when this fails: a program that was to write files only its user can read, started by
// way of such a process, writes ones every user can; or its caller's own files change with it.
func TestAProgramReplacedInAfterNarrowUmaskByKeepsTheMaskAndSoDoesItsChild(t *testing.T) {
	t.Parallel()
	const want = "mask 0077\nmask 0077\nmask 0022\n"
	if got := replaceSaid(t, "umask-replace", "0022"); got != want {
		t.Errorf("the program's mask, its child's and its caller's: %q, want %q", got, want)
	}
}

// TestAReplaceThatFailsSaysWhyAndTheProcessGoesOn: a Replace by a program that is missing, one with no
// execute bit and one that is no program returns, and matches ErrNotStarted and the system's error, and
// one with an argument too long matches ErrRefused and the system's error alone. After all four the
// process goes on, and starts a child.
//
// What it costs when this fails: a caller cannot tell a program that is missing from a host's refusal;
// or a process whose Replace failed can start nothing more, and waits for good where it tries.
func TestAReplaceThatFailsSaysWhyAndTheProcessGoesOn(t *testing.T) {
	t.Parallel()
	const want = "missing: ErrRefused ErrNotStarted ErrNotExist ENOENT\n" +
		"plain: ErrRefused ErrNotStarted ErrPermission EACCES\n" +
		"text: ErrRefused ErrNotStarted ENOEXEC\n" +
		"long: ErrRefused E2BIG\n" +
		"replaced\nstill here\n"
	if got := replaceSaid(t, "replace-fails", t.TempDir()); got != want {
		t.Errorf("what each Replace matched, then a child and the process: %q, want %q", got, want)
	}
}

// TestReplaceWaitsForADescriptorThatIsBeingMade: a Replace called while another goroutine holds
// syscall.ForkLock as a maker of descriptors does, between a descriptor's making and its marking to
// close at exec, execs only once that lock is let go.
//
// What it costs when this fails: a file or a socket another goroutine opens at that moment reaches the
// new program, which may read or write what was never handed to it.
func TestReplaceWaitsForADescriptorThatIsBeingMade(t *testing.T) {
	t.Parallel()
	if got, want := replaceSaid(t, "replace-locked"), "held\nreplaced\n"; got != want {
		t.Errorf("the holder of the lock and then the program: %q, want %q", got, want)
	}
}

// TestARunsDeadlineEndsTheProgramItsOwnWasReplacedBy: a program Run started that replaced itself by one
// that holds is ended at the run's Timeout, and leaves no process that holds the run's output.
//
// What it costs when this fails: a program gets out of its run's deadline by replacing itself, and goes
// on after the caller was told it had ended.
func TestARunsDeadlineEndsTheProgramItsOwnWasReplacedBy(t *testing.T) {
	t.Parallel()
	c := helperCmd(t, "replace-hold")
	c.Timeout = 5 * time.Second
	res, err := Run(t.Context(), c)
	if !endedWith(err, WhyDeadline) || errors.Is(err, Ended{WhyEscaped}) || res.Code != -1 {
		t.Errorf("a run whose program replaced itself: %v, Code %d, want Ended{%s} alone and Code -1", err, res.Code, WhyDeadline)
	}
	if _, err := strconv.Atoi(strings.TrimSuffix(string(res.Stdout), "\n")); err != nil {
		t.Errorf("the run's output is %q, want the pid the new program wrote before the deadline", res.Stdout)
	}
}
