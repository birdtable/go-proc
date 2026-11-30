package proc

import "testing"

// TestEndsWholeOnlyARunCgroupTheCallerIsNotIn: the ending ends a cgroup whole only when it is a run's
// own, by the name proc gives one, and the caller is neither in it nor below it.
func TestEndsWholeOnlyARunCgroupTheCallerIsNotIn(t *testing.T) {
	t.Parallel()
	run := "/user.slice/app.slice/" + runName()
	for _, c := range []struct {
		own, p string
		want   bool
	}{
		{"/user.slice/app.slice/tests.scope", run, true},
		{run, run, false},            // the caller's own
		{run + "/inner", run, false}, // the caller is below it
		{"/user.slice/app.slice/tests.scope", "/user.slice/app.slice", false}, // not a run's
		{"/", "/user.slice/app.slice/proc-0123", false},                       // a name proc does not give
	} {
		if got := endsWhole(c.own, c.p); got != c.want {
			t.Errorf("endsWhole(%q, %q) = %v, want %v", c.own, c.p, got, c.want)
		}
	}
}
