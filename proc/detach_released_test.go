//go:build linux || darwin

package proc

import (
	"os"
	"strconv"
	"testing"
)

// TestAReleasedLeaderReapedWithSIGCHLDIgnoredLeavesTheReaper: a helper that ignores SIGCHLD starts a
// tree with EndWithParent, releases its Leader and kills the leader, which the kernel reaps. The Wait
// after it gives no state and EINVAL, and the tree's reaper still runs: a released Leader lets nothing
// go, though its leader was reaped elsewhere.
//
// What it costs when this fails: Release's doc sends a caller that ignores SIGCHLD to Wait for a
// reason that is not so, or a tree given up by Release runs on past the starter it was to end with.
func TestAReleasedLeaderReapedWithSIGCHLDIgnoredLeavesTheReaper(t *testing.T) {
	t.Parallel()
	res, err := Run(t.Context(), helperCmd(t, "released-ignored", strconv.Itoa(os.Getpid())))
	if want := "released true refused true reaper true\n"; err != nil || string(res.Stdout) != want {
		t.Errorf("a released leader reaped by the kernel, in a helper: %v, stdout %q, stderr %q, want %q", err, res.Stdout, res.Stderr, want)
	}
}
