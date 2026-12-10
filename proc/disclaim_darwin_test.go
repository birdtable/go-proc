package proc

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestDisclaimHandsTheProgramItsArgvEnvironmentAndStreams: a helper started with Disclaim, through
// the shim, is given the argv, the environment and the stdin it would be given without it, and
// writes to the run's stdout; a Path the shim cannot exec ends the run with code 127 and the shim's
// reason on stderr, as a shell's does.
//
// What it costs when this fails: a caller that turns Disclaim on to sample an app hands its program
// another argv or environment, or none, than it asked for; or a start that failed reads as the
// program's own exit.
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

	notExec := filepath.Join(t.TempDir(), "not-a-program")
	if err := os.WriteFile(notExec, []byte("nothing to run\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c = helperCmd(t, "argv")
	c.Path, c.Disclaim = notExec, true
	res, err := Run(t.Context(), c)
	if err != nil || res.Code != 127 || !strings.Contains(string(res.Stderr), "the shim's start of the program failed") || len(res.Stdout) != 0 {
		t.Errorf("a Path the shim cannot exec: %v, Code %d, stdout %q, stderr %q; want code 127 and the shim's reason", err, res.Code, res.Stdout, res.Stderr)
	}
}

// TestTheDisclaimShimStartsNothingInASetIDProcess: the shim, handed an argv Run would write, in a
// process whose ids are not its real ones, returns an error and calls no exec, not even the one
// of no path; with its real ids it makes that first exec.
//
// What it costs when this fails: a set-user-id or set-group-id binary that links go-proc runs any
// program a local user names, with the binary's ids, by an argv[0] of the shim's mark; the
// binary need never set Disclaim, as the shim runs before main.
func TestTheDisclaimShimStartsNothingInASetIDProcess(t *testing.T) {
	t.Parallel()
	args := []string{modeDisclaim, "0", "3", "1", "/bin/echo"}
	for _, setID := range []bool{true, false} {
		execs := 0
		_, err := disclaimShim(func(string, []string, []string) error {
			execs++
			return syscall.EPERM
		}, func(int) ([]string, error) { return nil, nil }, nice{syscall.Getpriority, syscall.Setpriority}, func(...os.Signal) {}, setID, args)
		if setID && (err == nil || execs != 0) || !setID && execs != 1 {
			t.Errorf("the shim with set ids %v: %v, %d execs; want an error and none with them, and the first exec without", setID, err, execs)
		}
	}
}
