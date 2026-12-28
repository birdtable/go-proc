package proc

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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
// PriorityLow and with both, of a Path that names no file, of a file with no execute bit and of a
// program whose Dir is gone, which the shim's own start enters, returns an error that wraps ErrRefused,
// ErrNotStarted and the system's error, fs.ErrNotExist and fs.ErrPermission, and neither ErrNotHeld nor
// errors.ErrUnsupported, with Code -1 and nothing on stdout or stderr. A program that starts and itself
// exits 127 is Code 127 and a nil error under each of the three.
//
// What it costs when this fails: a program that was never started reads as one that ran and exited
// 127, so a caller that does not look at the code takes the run for done; a caller that runs again at
// PriorityNormal where the priority is refused does so for a program that is not there; a caller is
// told of a missing program by ErrNotStarted at one priority and not at another; or a program's own
// 127 reads as a start that failed.
func TestAProgramTheShimCannotStartIsRefusedWithTheSystemsErrorInside(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	notExec := filepath.Join(dir, "not-a-program")
	if err := os.WriteFile(notExec, []byte("nothing to run\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, through := range shimmed {
		for _, r := range []struct {
			what string
			edit func(*Cmd)
			want error
		}{
			{"a Path that names no file", func(c *Cmd) { c.Path = filepath.Join(dir, "missing") }, fs.ErrNotExist},
			{"a file with no execute bit", func(c *Cmd) { c.Path = notExec }, fs.ErrPermission},
			{"a program whose Dir is gone", func(c *Cmd) { c.Dir = filepath.Join(dir, "gone") }, fs.ErrNotExist},
		} {
			c := helperCmd(t, "argv")
			r.edit(&c)
			through(&c)
			res, err := Run(t.Context(), c)
			if !errors.Is(err, ErrRefused) || !errors.Is(err, ErrNotStarted) || !errors.Is(err, r.want) || errors.Is(err, ErrNotHeld) || errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("%s of %s: %v; want an error wrapping ErrRefused, ErrNotStarted and %v, and neither ErrNotHeld nor ErrUnsupported", name, r.what, err, r.want)
			}
			if res.Code != -1 || len(res.Stdout)+len(res.Stderr) != 0 {
				t.Errorf("%s of %s: Code %d, stdout %q, stderr %q; want -1 and no output", name, r.what, res.Code, res.Stdout, res.Stderr)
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

// TestAShimsOwnFailedStartIsTheProgramsOnlyWhereItsDirIsGone: the start of a shim, which enters the
// program's Dir and then execs this process's own binary, that failed with ENOENT or EACCES is given as
// it is where the run has no Dir or one that is there, and matches ErrNotStarted, ErrRefused and the
// errno where its Dir is gone.
//
// What it costs when this fails: a caller whose own binary was replaced or removed while it runs is
// told that the program it named is missing, and gives up a program that is there.
func TestAShimsOwnFailedStartIsTheProgramsOnlyWhereItsDirIsGone(t *testing.T) {
	t.Parallel()
	there := t.TempDir()
	for _, errno := range []syscall.Errno{syscall.ENOENT, syscall.EACCES} {
		failed := &fs.PathError{Op: "fork/exec", Path: "/x", Err: errno}
		for _, dir := range []string{"", there} {
			cmd := &process{Path: "/x", Args: []string{disclaimMark}, Dir: dir}
			if err := startFault(cmd, failed); err != error(failed) { //nolint:errorlint // it is given as it is, and not wrapped
				t.Errorf("a shim's start in Dir %q that failed with %v: %v, want it as it is", dir, errno, err)
			}
		}
		cmd := &process{Path: "/x", Args: []string{disclaimMark}, Dir: filepath.Join(there, "gone")}
		if err := startFault(cmd, failed); !errors.Is(err, ErrNotStarted) || !errors.Is(err, ErrRefused) || !errors.Is(err, errno) {
			t.Errorf("a shim's start in a Dir that is gone that failed with %v: %v, want ErrNotStarted, ErrRefused and it", errno, err)
		}
	}
}

// endsBeforeShim is the helper mode whose shim endsBeforeTheShim ends with code 3.
const endsBeforeShim = "ends-before-shim"

// sleepsBeforeShim is the helper mode whose shim endsBeforeTheShim holds for shimSleep.
const sleepsBeforeShim = "sleeps-before-shim"

// shimSleep is how long the shim of a run of sleepsBeforeShim sleeps before the shim's init, well
// past the Timeout its row gives the run.
const shimSleep = 30 * time.Second

// The test binary started as the shim of a run of endsBeforeShim ends with code 3 before the shim's
// init, and as the shim of a run of sleepsBeforeShim sleeps there for shimSleep: a package variable's
// initializer runs before every init function of its package, as an init of a package the caller's
// binary imports does before go-proc's. The first ends as such an init would that exits on a variable
// the shim's empty environment does not hold, and the second takes as long as a slow one does.
var _ = endsBeforeTheShim()

// endsBeforeTheShim ends this process with code 3 and a line on its stderr where it is the shim of a
// run of endsBeforeShim, sleeps for shimSleep where it is the shim of a run of sleepsBeforeShim, and
// returns true.
func endsBeforeTheShim() bool {
	if len(os.Args) == 0 || os.Args[0] != disclaimMark {
		return true
	}
	if slices.Contains(os.Args, helperMode+endsBeforeShim) {
		_, _ = os.Stderr.WriteString("a setting is missing\n") //nolint:forbidigo // cli.errors.3: the init this stands for says why on the process's own stderr
		os.Exit(3)                                             //nolint:revive // the init this stands for ends the process
	}
	if slices.Contains(os.Args, helperMode+sleepsBeforeShim) {
		time.Sleep(shimSleep) //nolint:forbidigo // the init this stands for takes this long, and the row's Timeout, far shorter, ends it
	}
	return true
}

// TestAShimHeldPastItsRunsTimeoutEndsDeadline: a run with Disclaim, with PriorityLow and with both,
// of a helper whose shim sleeps for shimSleep before go-proc's init, as endsBeforeTheShim makes it,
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

// errForeCut is the cause the rows below end a Foreground's context with.
var errForeCut = errors.New("the row ended the context")

// TestForegroundEndsAShimHeldPastItsContextsEnd: a Foreground at PriorityLow of a helper whose shim
// sleeps for shimSleep before go-proc's init, as endsBeforeTheShim makes it, whose context ends a
// second after the call, returns within ten seconds, with a Grace of zero and of five seconds: Code
// -1, End EndNone, none Held, and an error that wraps the context's cause and not ErrRefused. Started
// is not called, and no process of the shim's group is left.
//
// What it costs when this fails: a caller that ends its context while the shim starts waits for as
// long as an init of its own binary takes, without bound where that init hangs.
func TestForegroundEndsAShimHeldPastItsContextsEnd(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, grace := range []time.Duration{0, 5 * time.Second} {
		t.Run(grace.String(), func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeoutCause(t.Context(), time.Second, errForeCut)
			defer cancel()
			shim, started, began := 0, false, time.Now()
			res, err := foreground(ctx, Fore{Path: exe, Args: []string{helperMode + sleepsBeforeShim}, Env: Bare("GORACE"), Forward: []os.Signal{},
				Grace: grace, Priority: PriorityLow, Started: func(TreeID) error { started = true; return nil }},
				procFS{dir: procMount}, foreSeams{end: endsUnnamed(), began: func(pid int) { shim = pid }})
			if took := time.Since(began); took > 10*time.Second {
				t.Errorf("returned after %v, want within 10s of a context that ended after 1s", took)
			}
			if !errors.Is(err, errForeCut) || errors.Is(err, ErrRefused) || res.Code != -1 || res.End != EndNone || len(res.Held) != 0 {
				t.Errorf("%+v, %v; want the context's cause, not ErrRefused, Code -1, EndNone and none Held", res, err)
			}
			if started {
				t.Error("Started was called for a program that never started")
			}
			if shim == 0 || groupLives(shim) {
				t.Errorf("the shim's group %d is left, or no shim started", shim)
			}
		})
	}
}

// TestForegroundGivesTheContextsEndWhereTheShimReportsAtTheSameMoment: where both the shim's report and
// the context's end are there before Foreground reads either, the answer is the context's: Code -1,
// End EndNone and an error that wraps its cause and not ErrRefused, for a program that runs, which is
// ended, and for a file the shim could not start. Five runs of each, as which of the two the read
// meets first is not fixed.
//
// What it costs when this fails: a caller that ends its context gets a refusal on one run and the
// context's reason on the next, and blames its program for the first.
func TestForegroundGivesTheContextsEndWhereTheShimReportsAtTheSameMoment(t *testing.T) {
	t.Parallel()
	notExec := filepath.Join(t.TempDir(), "not-a-program")
	if err := os.WriteFile(notExec, []byte("nothing to run\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(t.TempDir(), "runs")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		f        Fore
		reported func(pid int) error
	}{
		"a program that runs": {
			Fore{Path: "/bin/sh", Args: []string{"-c", `echo runs > "$0"; exec sleep 60`, fifo}},
			func(int) error {
				_, err := os.ReadFile(fifo)
				return err //nolint:wrapcheck // the row says what it waited for
			},
		},
		"a file that cannot start": {Fore{Path: notExec}, exited},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c.f.Forward, c.f.Priority = []os.Signal{}, PriorityLow
			for run := range 5 {
				ctx, cancel := context.WithCancelCause(t.Context())
				res, err := foreground(ctx, c.f, procFS{dir: procMount}, foreSeams{end: endsUnnamed(), began: func(pid int) {
					if err := c.reported(pid); err != nil {
						t.Errorf("run %d: waiting for the shim's report: %v", run, err)
					}
					cancel(errForeCut)
				}})
				cancel(nil)
				if !errors.Is(err, errForeCut) || errors.Is(err, ErrRefused) || res.Code != -1 || res.End != EndNone || len(res.Held) != 0 {
					t.Errorf("run %d: %+v, %v; want the context's cause, not ErrRefused, Code -1, EndNone and none Held", run, res, err)
				}
			}
		})
	}
}

// TestAShimAnInitEndsIsRefusedAndTheErrorNamesTheInit: a run with Disclaim, with PriorityLow and with
// both, of a helper whose shim an initializer ends with code 3 and a line on stderr before go-proc's
// init, as endsBeforeTheShim makes it, gives an error that wraps ErrRefused, and neither ErrNotHeld nor
// errors.ErrUnsupported, with Code -1 and no output, the initializer's line included. Its text names an
// init function, a file replaced by another version, and set-user-id and set-group-id, the causes an
// empty report has.
//
// What it costs when this fails: the init's exit reads as the program's; or a caller whose own init ends
// the shim, or whose file was replaced, is sent to look at its file's bits.
func TestAShimAnInitEndsIsRefusedAndTheErrorNamesTheInit(t *testing.T) {
	t.Parallel()
	for name, through := range shimmed {
		c := helperCmd(t, endsBeforeShim)
		through(&c)
		res, err := Run(t.Context(), c)
		if !errors.Is(err, ErrRefused) || errors.Is(err, ErrNotHeld) || errors.Is(err, errors.ErrUnsupported) || res.Code != -1 || len(res.Stdout)+len(res.Stderr) != 0 {
			t.Errorf("%s of a helper whose shim an init ends: %v, Code %d, stdout %q, stderr %q; want ErrRefused alone, Code -1 and no output", name, err, res.Code, res.Stdout, res.Stderr)
			continue
		}
		for _, cause := range []string{"init function", "replaced by another version", "set-user-id", "set-group-id"} {
			if !strings.Contains(err.Error(), cause) {
				t.Errorf("%s of a helper whose shim an init ends: %v; want a text that names %q", name, err, cause)
			}
		}
	}
}

// TestAShimServesAnOlderVersionsWordsAsThatVersionDid: the test binary, started as the shim by each mode
// word of v0.36.0 to v0.50.0, written out here, starts the program, whose output and code are the
// process's own, and writes nothing to the descriptor after the environment's. For a program that is
// not there it exits 127 with a line of text that names the system's error, on that descriptor for a
// word that lowers the nice and on its stderr for the one that does not, and nothing on the other.
//
// What it costs when this fails: a caller built with one of those versions, still running once its file
// was replaced by this one, reads the byte of a shim that is ready as a refusal: it kills a PriorityLow
// program that had started, and one that runs again at PriorityNormal starts it twice. Its Disclaim
// runs, which hand the shim no such descriptor, each end with code 127 and no reason.
func TestAShimServesAnOlderVersionsWordsAsThatVersionDid(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	for word, low := range map[string]bool{"d": false, "l": true, "dl": true} {
		if got := startShim(t, exe, word, "/bin/echo", "started"); got.ran != nil || got.stdout != "started\n" || got.report+got.stderr != "" {
			t.Errorf("the word %q: %v, stdout %q, report %q, stderr %q; want the program's exit 0 and output, and no more", word, got.ran, got.stdout, got.report, got.stderr)
		}
		got := startShim(t, exe, word, missing)
		text, other := got.stderr, got.report
		if low {
			text, other = got.report, got.stderr
		}
		if exit := (*exec.ExitError)(nil); !errors.As(got.ran, &exit) || exit.ExitCode() != 127 || got.stdout+other != "" {
			t.Errorf("the word %q of a missing program: %v, stdout %q, report %q, stderr %q; want exit 127 and one line of text", word, got.ran, got.stdout, got.report, got.stderr)
		}
		if !strings.HasPrefix(text, "go-proc: the shim's start of the program failed: ") || !strings.HasSuffix(text, syscall.ENOENT.Error()+"\n") {
			t.Errorf("the word %q of a missing program: the reason %q, want that version's line with %q", word, text, syscall.ENOENT.Error())
		}
	}
}

// TestNoModeWordRunWritesIsOneAnOlderVersionKnew: the mode word Run writes for a run with Disclaim, with
// PriorityLow and with both is none of those v0.36.0 to v0.50.0 wrote, written out here, and the shim
// reads it back as that run.
//
// What it costs when this fails: a caller of this version whose file goes back to one of those, as in a
// rollback, starts a shim that takes the word for its own: it starts the program and reports nothing,
// so Run kills a program that had started and says it was refused.
func TestNoModeWordRunWritesIsOneAnOlderVersionKnew(t *testing.T) {
	t.Parallel()
	for _, r := range []struct{ disclaim, low bool }{{true, false}, {false, true}, {true, true}} {
		word := shimMode(r.disclaim, r.low)
		if slices.Contains([]string{"d", "l", "dl"}, word) {
			t.Errorf("Disclaim %t, PriorityLow %t: the mode word %q is one v0.50.0 knew", r.disclaim, r.low, word)
		}
		if disclaim, low, ok := modeOf(word); disclaim != r.disclaim || low != r.low || !ok {
			t.Errorf("Disclaim %t, PriorityLow %t: the word %q reads back as %t, %t, %t", r.disclaim, r.low, word, disclaim, low, ok)
		}
	}
}

// TestAShimWithSetIDsWritesNothing: a process of the shim's mark, handed the descriptors Run hands
// one, exits 127 in each row and writes nothing on its stderr. A copy of the test binary with its
// set-group-id bit, in a group of the test's user that is not its own, so that its ids are set, by this
// version's mode word and by each older one's, and the test binary itself with a mode word Run never
// writes, each leave the report empty. The control, the test binary with an argv Run writes for a
// program that is not there, reports that it was ready, and then the start's step and ENOENT. The
// copy, asked for a run with Disclaim, has it refused with ErrRefused and neither ErrNotHeld nor
// errors.ErrUnsupported, Code -1, and nothing on its stderr.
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
		"its own ids":                    {exe, modeDisclaim, []byte{shimReady, stepStart, byte(syscall.ENOENT)}},
		"no such mode":                   {exe, "x", nil},
		"set ids":                        {set, modeDisclaim, nil},
		"set ids and an older word":      {set, "d", nil},
		"set ids and an older low word":  {set, "l", nil},
		"set ids and an older pair word": {set, "dl", nil},
	} {
		got := startShim(t, r.path, r.mode, missing)
		if exit := (*exec.ExitError)(nil); !errors.As(got.ran, &exit) || exit.ExitCode() != 127 || got.report != string(r.want) || got.stderr != "" {
			t.Errorf("a shim with %s: %v, report %q, stderr %q; want exit 127, report %q and no stderr", name, got.ran, got.report, got.stderr, r.want)
		}
	}

	c := helperCmd(t, "disclaim-refused")
	c.Path = set
	res, err := Run(t.Context(), c)
	if want := "ids true\nrefused true not held false unsupported false code -1\n"; err != nil || res.Code != 0 || string(res.Stdout) != want || len(res.Stderr) != 0 {
		t.Errorf("a Disclaim Run from a binary with set ids: %v, Code %d, stdout %q, stderr %q; want %q", err, res.Code, res.Stdout, res.Stderr, want)
	}
}

// shimEnd is how a shim startShim started ended, and what it wrote to its stdout, to its report and to
// its stderr.
type shimEnd struct {
	ran                    error
	stdout, report, stderr string
}

// startShim starts path as the shim of the mode word for argv, as Run does: with an empty environment
// to read and a pipe to report on, after the standard streams. It waits for the shim, or the program it
// became, to end.
func startShim(t *testing.T, path, mode string, argv ...string) shimEnd {
	t.Helper()
	env, report := shimPipes(t)
	if _, err := env.w.Write(envStream(nil)); err != nil {
		t.Fatal(err)
	}
	if err := env.w.Close(); err != nil { // the shim reads its environment to the pipe's end
		t.Fatal(err)
	}
	var stdout, stderr strings.Builder
	cmd := exec.Command(path) //nolint:noctx // the test binary or its copy, as a shim the test waits for at once
	cmd.Args = append([]string{disclaimMark, mode, "0", "3", strconv.Itoa(len(argv))}, argv...)
	cmd.Env, cmd.Stdout, cmd.Stderr, cmd.ExtraFiles = []string{}, &stdout, &stderr, []*os.File{env.r, report.w}
	ran := cmd.Run()
	if err := report.w.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(report.r)
	if err != nil {
		t.Fatal(err)
	}
	return shimEnd{ran, stdout.String(), string(got), stderr.String()}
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
