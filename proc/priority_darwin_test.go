package proc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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
// cannot be set or reads back other than set, where its ids are not its real ones, where its mode
// word or its word of ignored signals is not one Run writes, where its environment cannot be read
// from the descriptor after the program's, or where its argv holds more than it counts; it reports
// to the descriptor after the environment's, which Run reads, but for a mode word it cannot read,
// which goes to stderr. A nice it lowered as asked goes on to the exec, with the nice set to
// lowNice of its own, the environment read, and the signals its word names ignored, with no call
// to ignore where it names none.
//
// What it costs when this fails: a shim whose setpriority failed starts the program at the
// caller's priority, the one thing PriorityLow promises it does not; its failure reads as the
// program's exit 127 on stderr; any argv[0] of the mark with a mode word it does not know starts a
// program; a caller that ignores SIGQUIT or SIGTERM starts a program a stray one ends, as Go's
// start of the shim puts every ignore but SIGHUP's and SIGINT's back to its default; or a shim
// handed none ignores every signal, as signal.Ignore of none does, SIGTERM's and SIGINT's too.
func TestTheShimNeverStartsALowProgramItCouldNotLower(t *testing.T) {
	t.Parallel()
	failed := syscall.EPERM
	quit := strconv.Itoa(1 << syscall.SIGQUIT)
	for name, r := range map[string]struct {
		mode, word     string
		setID          bool
		getErr, setErr error
		envErr         error
		extra          bool
		readsBack      int
		report         int
		execs          int
	}{
		"the read fails":         {mode: modeLow, word: quit, getErr: failed, report: 6},
		"the set fails":          {mode: modeLow, word: quit, setErr: failed, report: 6},
		"it reads back wrong":    {mode: modeLow, word: quit, readsBack: 1, report: 6},
		"no environment":         {mode: modeLow, word: quit, envErr: failed, report: 6},
		"more than counted":      {mode: modeLow, word: quit, extra: true, report: 6},
		"set ids":                {mode: modeLow, word: quit, setID: true, report: 2},
		"set ids, disclaimed":    {mode: modeDisclaim + modeLow, word: quit, setID: true, report: 2},
		"no mode":                {mode: "", word: quit, report: 2},
		"another mode":           {mode: "x", word: quit, report: 2},
		"the modes reversed":     {mode: modeLow + modeDisclaim, word: quit, report: 2},
		"no signal word":         {mode: modeLow, word: "", report: 6},
		"a signal word of hex":   {mode: modeLow, word: "0x8", report: 6},
		"bit 0":                  {mode: modeLow, word: "1", report: 6},
		"SIGKILL":                {mode: modeLow, word: strconv.Itoa(1 << syscall.SIGKILL), report: 6},
		"SIGSTOP":                {mode: modeLow, word: strconv.Itoa(1 << syscall.SIGSTOP), report: 6},
		"past 32 bits":           {mode: modeLow, word: "4294967296", report: 6},
		"lowered":                {mode: modeLow, word: quit, report: 6, execs: 1},
		"lowered, ignoring none": {mode: modeLow, word: "0", report: 6, execs: 1},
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
		execs, envFd := 0, 0
		var ignores [][]os.Signal
		args := []string{r.mode, r.word, "5", "1", "/bin/echo"}
		if r.extra {
			args = append(args, "A=1")
		}
		report, err := disclaimShim(func(string, []string, []string) error {
			execs++
			return syscall.EPERM
		}, func(fd int) ([]string, error) {
			envFd = fd
			return nil, r.envErr
		}, n.nice(), func(sigs ...os.Signal) { ignores = append(ignores, sigs) }, r.setID, args)
		if err == nil || report != r.report || execs != r.execs || execs == 1 && envFd != 5 {
			t.Errorf("%s: %v, to %d, %d execs; want an error to %d and %d execs", name, err, report, execs, r.report, r.execs)
		}
		if r.execs == 1 && nice != lowNice(3) {
			t.Errorf("%s: the shim's nice is %d, want %d", name, nice, lowNice(3))
		}
		var want [][]os.Signal
		if r.execs == 1 && r.word == quit {
			want = [][]os.Signal{{syscall.SIGQUIT}}
		}
		if !slices.EqualFunc(ignores, want, slices.Equal) {
			t.Errorf("%s: the shim ignored %v, want %v", name, ignores, want)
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
// Disclaim ends with code 127, as a shell's does, and a caller's ExtraFiles of spare capacity keeps
// the file past its length; a Foreground with Fore.Priority PriorityLow of the same Path returns such
// an error too, with Code -1 and End EndNone, its group ended. startAt, handed a shim's start, hands it the environment as envStream
// writes it on the descriptor after the program's, and a pipe after that: a start that writes a
// reason there and exits gives that reason as its check's error, with the shim killed for Run to
// reap, while one that writes nothing and exits is a start. Neither writes into the caller's own
// ExtraFiles.
//
// What it costs when this fails: a shim that could not lower its nice or start the program reads as
// a program that ran and exited 127, so a caller retries or blames the program; the shim's ends are
// written over a file the caller holds past its slice's length; or the program's environment, with
// any credential in it, is in an argv another local user reads by ps.
func TestALowStartTheShimCouldNotMakeIsAStartErrorNotTheProgramsExit(t *testing.T) {
	t.Parallel()
	notExec := filepath.Join(t.TempDir(), "not-a-program")
	if err := os.WriteFile(notExec, []byte("nothing to run\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spare, kept := devNulls(t)
	c := helperCmd(t, "argv")
	c.Path, c.Priority, c.ExtraFiles = notExec, PriorityLow, spare[:1]
	res, err := Run(t.Context(), c)
	if spare[1] != kept {
		t.Errorf("Run wrote over the file past ExtraFiles' length")
	}
	if !errors.Is(err, ErrNotHeld) || !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "the shim's start of the program failed") || res.Code != -1 || len(res.Stdout)+len(res.Stderr) != 0 {
		t.Errorf("a PriorityLow Path the shim cannot exec: %v, Code %d, stdout %q, stderr %q; want a start error wrapping ErrNotHeld with the shim's reason", err, res.Code, res.Stdout, res.Stderr)
	}
	fore, err := Foreground(t.Context(), Fore{Path: notExec, Priority: PriorityLow})
	if !errors.Is(err, ErrNotHeld) || !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "the shim's start of the program failed") || fore.Code != -1 || fore.End != EndNone {
		t.Errorf("a PriorityLow Fore of a Path the shim cannot exec: %+v, %v; want a start error wrapping ErrNotHeld with the shim's reason", fore, err)
	}

	env := []string{"A=1", "B=two words"}
	for script, want := range map[string]string{"cat <&4; printf 'it failed' >&5; exit 127": "it failed", "cat <&4; exit 0": ""} {
		cmd := exec.Command("/bin/sh", "-c", script) //nolint:noctx,gosec // G204: one of the test's two scripts, in a shell the test waits for at once
		var out strings.Builder
		cmd.Args[0], cmd.Stdout = disclaimMark, &out
		spare, kept := devNulls(t)
		cmd.ExtraFiles = spare[:1]
		check, err := startAt(cmd, PriorityLow, env, cmd.Start)
		if err == nil {
			err = check()
		}
		waited := cmd.Wait()
		if spare[1] != kept || len(cmd.ExtraFiles) != 1 {
			t.Errorf("%q: ExtraFiles %d, the file past their length kept %v; want them as they were", script, len(cmd.ExtraFiles), spare[1] == kept)
		}
		if want == "" {
			if err != nil || waited != nil || out.String() != string(envStream(env)) {
				t.Errorf("a start that reports nothing: %v, waited %v, read %q; want none, and the environment as envStream writes it", err, waited, out.String())
			}
			continue
		}
		if !errors.Is(err, ErrNotHeld) || !strings.Contains(fmtErr(err), want) {
			t.Errorf("a start that reports %q: %v; want the report as an error wrapping ErrNotHeld", want, err)
		}
	}
}

// TestTheShimGivesTheProgramTheEnvironmentOSExecGives: a PriorityLow run, which macOS starts through
// the shim, of a program that writes its environment, with an Env that names K twice, K=a then K=b,
// gives it K=b alone, and the whole environment a PriorityNormal run gives, which os/exec starts.
// startAt, handed a shim's start, writes on its descriptor the environment os/exec's Environ gives
// for one with a name twice, an empty entry and a name with no "=" twice; one with an entry that
// holds a NUL is errNUL, and its start is never called.
//
// What it costs when this fails: a program started at PriorityLow on macOS holds a variable twice,
// and reads the value its caller overrode, as getenv takes the first; or an entry with a NUL in it
// reaches the program cut at the NUL, where os/exec refuses it.
func TestTheShimGivesTheProgramTheEnvironmentOSExecGives(t *testing.T) {
	t.Parallel()
	var got [2]string
	for i, p := range []Priority{PriorityNormal, PriorityLow} {
		c := helperCmd(t, "env")
		c.Env, c.Priority = append(c.Env, "K=a", "K=b"), p
		res, err := Run(t.Context(), c)
		if err != nil || res.Code != 0 {
			t.Fatalf("a run at %d of the env helper: %v, Code %d, stderr %q", p, err, res.Code, res.Stderr)
		}
		got[i] = "\x00" + string(res.Stdout)
	}
	if got[1] != got[0] || !strings.Contains(got[1], "\x00K=b\x00") || strings.Contains(got[1], "\x00K=a\x00") {
		ks := slices.DeleteFunc(strings.Split(got[1], "\x00"), func(kv string) bool { return !strings.HasPrefix(kv, "K=") })
		t.Errorf("the environment of a PriorityLow run with K=a then K=b: K is %q, the same as a PriorityNormal run's: %t; want K=b alone and the same", ks, got[1] == got[0])
	}

	env := []string{"K=a", "L=1", "", "M", "K=b", "M"}
	cmd := exec.Command("/bin/sh", "-c", "cat <&3") //nolint:noctx // a shell the test waits for at once
	var out strings.Builder
	cmd.Args[0], cmd.Stdout = disclaimMark, &out
	check, err := startAt(cmd, PriorityLow, env, cmd.Start)
	if err == nil {
		err = check()
	}
	want := envStream((&exec.Cmd{Env: env}).Environ())
	if waited := cmd.Wait(); err != nil || waited != nil || out.String() != string(want) {
		t.Errorf("the shim's environment of %q: %v, waited %v, read %q; want %q, as os/exec gives it", env, err, waited, out.String(), want)
	}
	started := false
	nul := exec.Command("/bin/sh", "-c", "exit 0") //nolint:noctx // a command never started
	nul.Args[0] = disclaimMark
	if _, err := startAt(nul, PriorityLow, []string{"K=a\x00b"}, func() error { started = true; return nil }); !errors.Is(err, errNUL) || started {
		t.Errorf("an entry with a NUL: %v, started %v; want errNUL and no start", err, started)
	}
}

// TestALowStartFromASetIDFileIsRefusedThoughItsIdsAreItsOwn: a copy of the test binary, owned by
// the test's user, in the group its folder gives it, with its set-user-id bit set, or its
// set-group-id bit, reads its mode back with the bit, runs with its effective ids its real ones
// (ids false), as a set-id binary that has dropped to them does, and its Run and its Foreground at
// PriorityLow are each refused with errLowSetID, Code -1, before anything starts. Where the
// folder's group is not one the test's user runs as, the copy's ids are set and the row fails on
// ids true: it never passes on the refusal of the ids alone.
//
// What it costs when this fails: a set-id binary that dropped its ids passes the refusal, and its
// shim, an exec of the same file, runs with the file's ids where its owner is not the caller,
// starts nothing and exits 127: the caller reads a program that failed, not a start refused.
func TestALowStartFromASetIDFileIsRefusedThoughItsIdsAreItsOwn(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	for _, bit := range []fs.FileMode{fs.ModeSetuid, fs.ModeSetgid} {
		copied := filepath.Join(t.TempDir(), "proc.test")
		err := os.WriteFile(copied, binary, 0o700)
		if err == nil {
			err = os.Chmod(copied, 0o755|bit)
		}
		var info fs.FileInfo
		if err == nil {
			info, err = os.Stat(copied)
		}
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&bit == 0 {
			t.Fatalf("the copy's mode is %v after a chmod to %v: the system cleared the bit", info.Mode(), 0o755|bit)
		}
		c := helperCmd(t, "priority-refused")
		c.Path = copied
		res, err := Run(t.Context(), c)
		if err != nil || res.Code != 0 || string(res.Stdout) != "ids false\nrun true -1\nfore true -1\n" {
			t.Errorf("a PriorityLow Run and Foreground from a copy %v: %v, Code %d, stdout %q, stderr %q; want each refused with errLowSetID before it starts", bit, err, res.Code, res.Stdout, res.Stderr)
		}
	}
}

// devNulls is a slice of two files of the null device, and its second: a caller's ExtraFiles of
// spare capacity is its first alone.
func devNulls(t *testing.T) ([]*os.File, *os.File) {
	t.Helper()
	files := make([]*os.File, 2)
	for i := range files {
		f, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		files[i] = f
	}
	return files, files[1]
}

// TestTheShimsEnvironmentIsReadWholeOrNotAtAll: envFrom reads back what envStream wrote, an empty
// environment and entries with spaces, equals signs and newlines included, and refuses a stream cut
// short anywhere, one with more entries than it counts, and one past envMax.
//
// What it costs when this fails: a program the shim starts gets part of its environment, or another,
// when the caller's write was cut short, and runs with a setting it was never given or without one
// it was.
func TestTheShimsEnvironmentIsReadWholeOrNotAtAll(t *testing.T) {
	t.Parallel()
	for _, env := range [][]string{{}, {"A=1"}, {"A=a b=c", "B=\nline", "C="}} {
		stream := envStream(env)
		if got, err := envFrom(stream); err != nil || !slices.Equal(got, env) {
			t.Errorf("%q: read back %q, %v", env, got, err)
		}
		for cut := range len(stream) {
			if got, err := envFrom(stream[:cut]); err == nil {
				t.Errorf("%q cut at %d: read %q, want an error", env, cut, got)
			}
		}
		if got, err := envFrom(append(stream, "D=1\x00"...)); err == nil {
			t.Errorf("%q with one more than counted: read %q, want an error", env, got)
		}
	}
	if _, err := envFrom(envStream([]string{strings.Repeat("x", envMax)})); err == nil {
		t.Errorf("a stream past envMax: read, want an error")
	}
}

// TestAShimNoLongerThisProcesssChildIsSentNothing: a shim's report ends its start, and the ask after its
// pid is planted, as is the signal, which is recorded and not sent. A yes, the control, sends SIGKILL to
// the shim's pid; a no sends nothing, and an ask that fails sends nothing and is in the error. Each gives
// the report's error, and closes the end the environment is written to.
//
// What it costs when this fails: in a caller that ignores SIGCHLD, a PriorityLow start that fails kills a
// process that has taken the shim's pid; or a shim that waits for its environment is left running.
func TestAShimNoLongerThisProcesssChildIsSentNothing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		is    bool
		err   error
		sends int
	}{"yes": {true, nil, 1}, "no": {false, nil, 0}, "failed": {false, errAsk, 0}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			shim := holding(t)
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			er, ew, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = er.Close() })
			if _, err := w.WriteString("the test's report"); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			signal, all := recorded()
			by := unnamedEnd{signal: signal, ask: func(int) (bool, error) { return c.is, c.err }}
			got := shimStarted(by, shim, r, ew, nil, nil)
			if !errors.Is(got, errLowHelper) || errors.Is(got, errAsk) != (c.err != nil) {
				t.Errorf("the start's error: %v, want the report's, and the failed ask's: %t", got, c.err != nil)
			}
			if want := slices.Repeat([]sent{{shim.Process.Pid, syscall.SIGKILL}}, c.sends); !slices.Equal(*all, want) {
				t.Errorf("the start sent %v, want %v", *all, want)
			}
			if err := ew.Close(); !errors.Is(err, os.ErrClosed) {
				t.Errorf("closing the environment's end again: %v, want it closed already", err)
			}
		})
	}
}

// fmtErr is err's text, or "" for nil.
func fmtErr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
