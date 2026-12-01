package proc

import (
	"fmt"
	"testing"
)

// TestALaggingJobCountReadsLeftByWhatTheJobLists: each count of the run's job's active processes is
// one more than Windows gives, as a count that still holds a process that has ended is, at both of
// jobLeft's reads. A program that starts nothing gives Left false and Held nil: the listing read after
// the count holds nothing but the program, which has been waited for, so no process of the job
// runs. A program that leaves a worker running gives Left true, the worker Held's one entry, as
// without the lag. Each with and without Terminal, which gives the tree a console host that may end
// after the program, and is waited for.
//
// What it costs when this fails: a run whose program starts nothing reads Left true, Held naming
// nothing, at the instant its job's count lags behind its listing, as a loaded machine has it, so a
// caller that fails closed on Left refuses a run that left nothing; or, for the worker, a program
// that leaves work running reads Left false.
func TestALaggingJobCountReadsLeftByWhatTheJobLists(t *testing.T) {
	t.Parallel()
	for _, r := range []struct {
		name string
		args []string
		want bool
	}{
		{"a program that leaves a worker running", []string{"leave"}, true},
		{"a program that starts nothing", []string{"write", "0", "0", "exit"}, false},
	} {
		for _, terminal := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, Terminal %v", r.name, terminal), func(t *testing.T) {
				t.Parallel()
				c := helperCmd(t, r.args[0], r.args[1:]...)
				c.Terminal = terminal
				c.seam = &seams{countLag: 1}
				res, err := Run(t.Context(), c)
				if err != nil || res.Code != 0 {
					t.Fatalf("%s: %v, Code %d, stderr %q, want exit 0", r.name, err, res.Code, res.Stderr)
				}
				if res.Left != r.want || !heldTheWorker(res, c.Path) {
					t.Errorf("%s, its job's count one high: Left %v, Held %+v, want Left %v, Held nil where Left is false and the worker alone where it is true", r.name, res.Left, res.Held, r.want)
				}
			})
		}
	}
}
