//go:build darwin || linux

package awake

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/birdtable/go-proc/proc"
)

func TestAHelperThatFailsIsReleasesErrorAndAnAskedEndIsNot(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		res  proc.Result
		err  error
		want string // "" is nil
	}{
		{name: "the pid ended", res: proc.Result{Code: 0}},
		{name: "the hold was ended", res: proc.Result{Code: -1}, err: errors.Join(proc.Ended{Why: proc.WhyCancelled}, errors.New("cause"))},
		{name: "a code not 0", res: proc.Result{Code: 1, Stderr: []byte("Failed to inhibit: Access denied\n")}, want: "/bin/helper exited 1: Failed to inhibit: Access denied"},
		{name: "a run proc ended", res: proc.Result{Code: -1}, err: proc.Ended{Why: proc.WhyCap}, want: "/bin/helper: "},
		{name: "a refused run", res: proc.Result{Code: -1}, err: proc.ErrRefused, want: "/bin/helper: "},
	}
	for _, c := range cases {
		got := ended("/bin/helper", c.res, c.err)
		switch {
		case c.want == "" && got != nil:
			t.Errorf("%s: %v, want nil", c.name, got)
		case c.want != "" && (got == nil || !strings.Contains(got.Error(), c.want)):
			t.Errorf("%s: %v, want an error with %q", c.name, got, c.want)
		case c.err != nil && c.want != "" && !errors.Is(got, c.err):
			t.Errorf("%s: %v does not wrap %v", c.name, got, c.err)
		}
	}
}

// fakeStart is run over the test binary as the helper in mode, the line Linux's helper writes
// awaited, as start runs systemd-inhibit.
func fakeStart(mode string) func(context.Context, int) (*holding, error) {
	return func(ctx context.Context, pid int) (*holding, error) {
		exe, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("the test binary: %w", err)
		}
		return run(ctx, pid, []string{exe, helperInhibit, mode, strconv.Itoa(pid)}, true)
	}
}

// fakeName is the fake helper's name in the process table, the test binary's.
func fakeName() string {
	exe, err := os.Executable()
	if err != nil {
		return "awake.test"
	}
	return filepath.Base(exe)
}

func TestASystemThatRefusesTheHoldIsErrUnsupportedWithItsMessage(t *testing.T) { //nolint:paralleltest // serial: it counts the helpers this process runs, which a parallel hold adds to
	pid, _ := running(t)
	for _, c := range []struct{ mode, want string }{
		{fakeRefuse, "exited 1: " + polkitRefusal},
		{fakeQuiet, "ended before it held"},
	} {
		h, err := hold(t.Context(), pid, fakeStart(c.mode))
		if !errors.Is(err, errors.ErrUnsupported) || err == nil || !strings.Contains(err.Error(), c.want) || h != nil {
			t.Errorf("%s: hold = %v, %v; want nil and errors.ErrUnsupported with %q", c.mode, h != nil, err, c.want)
		}
		if h != nil {
			_ = h.release()
		}
	}
	if pids := others(t, pid); len(pids) != 0 {
		t.Errorf("a refused hold left helpers %v running", pids)
	}
}

func TestACtxThatEndsBeforeTheSystemAnswersIsTheRefusalWithItsCause(t *testing.T) { //nolint:paralleltest // serial: it counts the helpers this process runs, which a parallel hold adds to
	pid, _ := running(t)
	cause := errors.New("the caller is done")
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	type answer struct {
		h   *holding
		err error
	}
	got := make(chan answer, 1)
	go func() {
		h, err := hold(ctx, pid, fakeStart(fakeSilent))
		got <- answer{h, err}
	}()
	helper := helperOf(t, pid)
	cancel(cause)
	a := <-got
	if !errors.Is(a.err, cause) || errors.Is(a.err, errors.ErrUnsupported) || a.h != nil {
		t.Fatalf("hold = %v, %v; want nil and %v, not errors.ErrUnsupported", a.h != nil, a.err, cause)
	}
	gone(t, "the helper", helper)
}
