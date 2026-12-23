package proc

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestDisclaimHandsTheProgramItsArgvEnvironmentAndStreams: a helper started with Disclaim, through
// the shim, is given the argv, the environment and the stdin it would be given without it, and
// writes to the run's stdout. A Path the shim cannot exec was the last row here, and pinned code 127
// with the shim's reason on stderr: it is a refusal now, and
// TestAProgramTheShimCannotStartIsRefusedWithTheSystemsErrorInside holds it.
//
// What it costs when this fails: a caller that turns Disclaim on to sample an app hands its program
// another argv or environment, or none, than it asked for.
func TestDisclaimHandsTheProgramItsArgvEnvironmentAndStreams(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"argv", "env"} {
		plain, err := Run(t.Context(), helperCmd(t, mode, "an argument", ""))
		if err != nil || plain.Code != 0 {
			t.Fatalf("%s without Disclaim: %v, Code %d, stderr %q", mode, err, plain.Code, plain.Stderr)
		}
		c := helperCmd(t, mode, "an argument", "")
		c.Disclaim = true
		got, err := Run(t.Context(), c)
		if err != nil || got.Code != 0 || string(got.Stdout) != string(plain.Stdout) {
			t.Errorf("%s with Disclaim: %v, Code %d, stdout %q, stderr %q; want what it gives without, %q", mode, err, got.Code, got.Stdout, got.Stderr, plain.Stdout)
		}
	}
	c := helperCmd(t, "stdin")
	c.Disclaim, c.Stdin = true, strings.NewReader("through the shim\n")
	if res, err := Run(t.Context(), c); err != nil || res.Code != 0 || string(res.Stdout) != "through the shim\n" {
		t.Errorf("stdin with Disclaim: %v, Code %d, stdout %q, stderr %q", err, res.Code, res.Stdout, res.Stderr)
	}
}

// shimmed is each way a Cmd goes through the shim, by name.
var shimmed = map[string]func(*Cmd){ //nolint:gochecknoglobals // the rows' fixed list
	"Disclaim":                 func(c *Cmd) { c.Disclaim = true },
	"PriorityLow":              func(c *Cmd) { c.Priority = PriorityLow },
	"Disclaim and PriorityLow": func(c *Cmd) { c.Disclaim, c.Priority = true, PriorityLow },
}

// TestAProgramTheShimCannotStartIsRefusedWithTheSystemsErrorInside: a run with Disclaim, with
// PriorityLow and with both, of a Path that names no file and of a file with no execute bit, returns
// an error that wraps ErrRefused and the system's error, fs.ErrNotExist and fs.ErrPermission, and
// neither ErrNotHeld nor errors.ErrUnsupported, with Code -1 and nothing on stdout or stderr. A
// program that starts and itself exits 127 is Code 127 and a nil error under each of the three.
//
// What it costs when this fails: a program that was never started reads as one that ran and exited
// 127, so a caller that does not look at the code takes the run for done; a caller that runs again at
// PriorityNormal where the priority is refused does so for a program that is not there; or a
// program's own 127 reads as a start that failed.
func TestAProgramTheShimCannotStartIsRefusedWithTheSystemsErrorInside(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	notExec := filepath.Join(dir, "not-a-program")
	if err := os.WriteFile(notExec, []byte("nothing to run\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, through := range shimmed {
		for path, want := range map[string]error{filepath.Join(dir, "missing"): fs.ErrNotExist, notExec: fs.ErrPermission} {
			c := helperCmd(t, "argv")
			c.Path = path
			through(&c)
			res, err := Run(t.Context(), c)
			if !errors.Is(err, ErrRefused) || !errors.Is(err, want) || errors.Is(err, ErrNotHeld) || errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("%s of a program that gives %v: %v; want an error wrapping ErrRefused and it, and neither ErrNotHeld nor ErrUnsupported", name, want, err)
			}
			if res.Code != -1 || len(res.Stdout)+len(res.Stderr) != 0 {
				t.Errorf("%s of a program that gives %v: Code %d, stdout %q, stderr %q; want -1 and no output", name, want, res.Code, res.Stdout, res.Stderr)
			}
		}
		c := helperCmd(t, "argv")
		c.Path, c.Args = "/bin/sh", []string{"-c", "exit 127"}
		through(&c)
		if res, err := Run(t.Context(), c); err != nil || res.Code != 127 {
			t.Errorf("%s of a program that exits 127: %v, Code %d, stderr %q; want its code and no error", name, err, res.Code, res.Stderr)
		}
	}
}

// sleepsBeforeShim is the helper mode whose shim sleepsBeforeTheShim holds for shimSleep.
const sleepsBeforeShim = "sleeps-before-shim"

// shimSleep is how long the shim of a run of sleepsBeforeShim sleeps before the shim's init, well
// past the Timeout its row gives the run.
const shimSleep = 30 * time.Second

// The test binary started as the shim of a run of sleepsBeforeShim sleeps for shimSleep before the
// shim's init: a package variable's initializer runs before every init function of its package, as a
// slow init of a package the caller's binary imports does before go-proc's.
var _ = sleepsBeforeTheShim()

// sleepsBeforeTheShim sleeps for shimSleep where this process is the shim of a run of
// sleepsBeforeShim, and returns true.
func sleepsBeforeTheShim() bool {
	if len(os.Args) > 0 && os.Args[0] == disclaimMark && slices.Contains(os.Args, helperMode+sleepsBeforeShim) {
		time.Sleep(shimSleep) //nolint:forbidigo // the init this stands for takes this long, and the row's Timeout, far shorter, ends it
	}
	return true
}

// TestAShimHeldPastItsRunsTimeoutEndsDeadline: a run with Disclaim, with PriorityLow and with both,
// of a helper whose shim sleeps for shimSleep before go-proc's init, as sleepsBeforeTheShim makes it,
// under a Timeout of a second, ends with WhyDeadline and Code -1, not ErrRefused with errShimEnded,
// and gives no output.
//
// What it costs when this fails: a caller that asks ErrRefused first takes a run cut while its shim
// starts for one refused, and is told its binary may be set-user-id or set-group-id; one that cancels
// many runs at once meets this on every run then starting.
func TestAShimHeldPastItsRunsTimeoutEndsDeadline(t *testing.T) {
	t.Parallel()
	for name, through := range shimmed {
		c := helperCmd(t, sleepsBeforeShim)
		c.Timeout = time.Second
		through(&c)
		res, err := Run(t.Context(), c)
		if !endedWith(err, WhyDeadline) || errors.Is(err, ErrRefused) || res.Code != -1 || len(res.Stdout)+len(res.Stderr) != 0 {
			t.Errorf("%s of a helper whose shim sleeps past the Timeout: %v, Code %d, stdout %q, stderr %q; want WhyDeadline, not ErrRefused, Code -1 and no output", name, err, res.Code, res.Stdout, res.Stderr)
		}
	}
}

// TestAShimWithSetIDsWritesNothing: a process of the shim's mark, handed the descriptors Run hands
// one, exits 127 in each row and writes nothing on its stderr. A copy of the test binary with its
// set-group-id bit, in a group of the test's user that is not its own, so that its ids are set, and
// the test binary itself with a mode word Run never writes, each leave the report empty. The control,
// the test binary with an argv Run writes for a program that is not there, reports that it was ready,
// and then the start's step and ENOENT. The copy, asked for a run with Disclaim, has it refused with
// ErrRefused and neither ErrNotHeld nor errors.ErrUnsupported, Code -1, and nothing on its stderr.
//
// What it costs when this fails: a set-id binary that links go-proc writes, with its file's ids, to a
// descriptor whoever started it names; or a set-id binary's own Disclaim run, whose shim starts
// nothing, reads as a program that ran.
func TestAShimWithSetIDsWritesNothing(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	set := setGroupIDCopy(t, exe)
	missing := filepath.Join(t.TempDir(), "missing")
	for name, r := range map[string]struct {
		path, mode string
		want       []byte
	}{
		"its own ids":  {exe, modeDisclaim, []byte{shimReady, stepStart, byte(syscall.ENOENT)}},
		"no such mode": {exe, "x", nil},
		"set ids":      {set, modeDisclaim, nil},
	} {
		env, report := shimPipes(t)
		if _, err := env.w.Write(envStream(nil)); err != nil {
			t.Fatal(err)
		}
		if err := env.w.Close(); err != nil { // the shim reads its environment to the pipe's end
			t.Fatal(err)
		}
		var stderr strings.Builder
		cmd := exec.Command(r.path) //nolint:noctx,gosec // G204: the test binary or its copy, as a shim the test waits for at once
		cmd.Args = []string{disclaimMark, r.mode, "0", "3", "1", missing}
		cmd.Env, cmd.Stderr, cmd.ExtraFiles = []string{}, &stderr, []*os.File{env.r, report.w}
		ran := cmd.Run()
		if err := report.w.Close(); err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(report.r)
		if err != nil {
			t.Fatal(err)
		}
		if exit := (*exec.ExitError)(nil); !errors.As(ran, &exit) || exit.ExitCode() != 127 || !bytes.Equal(got, r.want) || stderr.Len() != 0 {
			t.Errorf("a shim with %s: %v, report %q, stderr %q; want exit 127, report %q and no stderr", name, ran, got, stderr.String(), r.want)
		}
	}

	c := helperCmd(t, "disclaim-refused")
	c.Path = set
	res, err := Run(t.Context(), c)
	if want := "ids true\nrefused true not held false unsupported false code -1\n"; err != nil || res.Code != 0 || string(res.Stdout) != want || len(res.Stderr) != 0 {
		t.Errorf("a Disclaim Run from a binary with set ids: %v, Code %d, stdout %q, stderr %q; want %q", err, res.Code, res.Stdout, res.Stderr, want)
	}
}

// ends is a pipe's two ends.
type ends struct{ r, w *os.File }

// shimPipes is the two pipes a shim is handed: the one its environment is read from, and the one it
// reports on. Each end still open when the test ends is closed then.
func shimPipes(t *testing.T) (env, report ends) {
	t.Helper()
	var made [2]ends
	for i := range made {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.Close(), w.Close() })
		made[i] = ends{r, w}
	}
	return made[0], made[1]
}

// setGroupIDCopy is a copy of the binary exe that only the test's user may run, with its
// set-group-id bit, in a group the test's user is in and does not run as: a process of it has set ids.
func setGroupIDCopy(t *testing.T, exe string) string {
	t.Helper()
	own := os.Getgid()            //nolint:forbidigo // arch.ports.24: proc is the platform library, and this file is macOS's alone
	groups, err := os.Getgroups() //nolint:forbidigo // arch.ports.24: see above
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(groups, func(g int) bool { return g != own })
	if i < 0 {
		t.Fatalf("the test's user is in no group but %d, so no copy of the test binary can have set ids", own)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(t.TempDir(), "proc.test")
	err = writeExe(copied, binary)
	if err == nil {
		err = os.Chown(copied, -1, groups[i]) //nolint:forbidigo // arch.ports.24: see above
	}
	if err == nil {
		err = os.Chmod(copied, 0o700|fs.ModeSetgid)
	}
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(copied)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&fs.ModeSetgid == 0 {
		t.Fatalf("the copy's mode is %v after a chmod with the set-group-id bit: the system cleared it", info.Mode())
	}
	return copied
}

// TestTheDisclaimShimStartsNothingInASetIDProcess: the shim, handed an argv Run would write, in a
// process whose ids are not its real ones, returns an error, names no descriptor to report on, and
// calls no exec, not even the one of no path; with its real ids it makes that first exec, and reports
// after the environment's descriptor.
//
// What it costs when this fails: a set-user-id or set-group-id binary that links go-proc runs any
// program a local user names, with the binary's ids, by an argv[0] of the shim's mark; the
// binary need never set Disclaim, as the shim runs before main.
func TestTheDisclaimShimStartsNothingInASetIDProcess(t *testing.T) {
	t.Parallel()
	args := []string{modeDisclaim, "0", "3", "1", "/bin/echo"}
	for _, setID := range []bool{true, false} {
		execs, want := 0, 4
		if setID {
			want = noReportFd
		}
		report, _, err := disclaimShim(func(string, []string, []string) error {
			execs++
			return syscall.EPERM
		}, func(int) ([]string, error) { return nil, nil }, nice{syscall.Getpriority, syscall.Setpriority}, func(...os.Signal) {}, setID, args)
		if setID && (err == nil || execs != 0) || !setID && execs != 1 {
			t.Errorf("the shim with set ids %v: %v, %d execs; want an error and none with them, and the first exec without", setID, err, execs)
		}
		if report != want {
			t.Errorf("the shim with set ids %v reports on %d, want %d", setID, report, want)
		}
	}
}
