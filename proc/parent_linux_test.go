package proc

import (
	"strings"
	"testing"
)

// TestALeaderWithEndWithParentEndsWithItsCallerByItsDeathSignalAlone: on Linux, with a reaper that
// reads its pipe to the end and kills nothing, the leader of a run with EndWithParent is still gone
// within goneWithin once its caller is killed by SIGKILL: its parent death signal, armed on
// the thread Run held from the start, ended it. Its grandchild is not reached so, and ends with
// the test binary, as it holds while that lives.
//
// What it costs when this fails: the leader's death signal fires with no thread held, at a thread's
// end the run never chose, or never, and a caller killed before the reaper reads the group leaves
// the leader running.
func TestALeaderWithEndWithParentEndsWithItsCallerByItsDeathSignalAlone(t *testing.T) {
	t.Parallel()
	tree := killedCaller(t, "/bin/sh", "-c", "cat >/dev/null")
	goneBy(t, tree[0])
}

// TestAContainedOrPriorityLowRunWithEndWithParentEndsAsWithoutIt: on Linux, a PriorityLow run, and a
// Contained run held to 64 MiB, each with EndWithParent, run to their own end, Code 0: neither
// leader is given a parent death signal. A PriorityLow start's thread ends once the program starts,
// which would send it at once; a Contained leader starts in a pid namespace of its own, where Go's
// start reads its parent as gone and kills it at once. Where no cgroup is delegated, or cgroup v2
// has no nsdelegate, the Contained run is refused before its start.
//
// What it costs when this fails: asking a low-priority or a contained run to end with its caller
// kills it as it starts.
func TestAContainedOrPriorityLowRunWithEndWithParentEndsAsWithoutIt(t *testing.T) {
	t.Parallel()
	low := helperCmd(t, "write", "5", "0", "exit")
	low.EndWithParent, low.Priority = true, PriorityLow
	if res, err := Run(t.Context(), low); err != nil || res.Code != 0 || string(res.Stdout) != "ooooo" {
		t.Errorf("a PriorityLow run with EndWithParent: %v, Code %d, End %q, stdout %q, want Code 0 and ooooo", err, res.Code, res.End, res.Stdout)
	}
	const what = "a Contained run with EndWithParent"
	contained := containedCmd(t, what, "none", "16", "exit", "")
	contained.EndWithParent = true
	res, held, err := runContained(t, what, contained)
	if held && (err != nil || res.Code != 0 || !strings.HasSuffix(string(res.Stdout), "survived\n")) {
		t.Errorf("%s: %v, Code %d, End %q, stdout %q, want no error, Code 0 and survived", what, err, res.Code, res.End, res.Stdout)
	}
}
