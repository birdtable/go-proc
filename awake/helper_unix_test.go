//go:build darwin || linux

package awake

import (
	"errors"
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
