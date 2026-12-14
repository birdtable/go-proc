//go:build unix

package proc

import (
	"strconv"
	"strings"
	"testing"
)

// TestOwnCPULeavesOutAChildItWaitedFor: a helper reads OwnCPU, starts a burn that takes burnFor of
// CPU time, at least half in user code and the rest in either, reads its line, waits for it, and reads
// OwnCPU again. Neither read is an error, and the second is no less than the first and under it plus
// half of burnFor, while the burn read at least burnFor of itself: the helper only waits while the
// burn spins, so the burn's time, which getrusage(RUSAGE_CHILDREN) now holds, is not in its own.
//
// What it costs when this fails: a caller that reads its own CPU to bill or bound its own work counts
// every program it ran and waited for as its own, and its figure is wrong by up to all of a child's
// time.
func TestOwnCPULeavesOutAChildItWaitedFor(t *testing.T) {
	t.Parallel()
	res, err := Run(t.Context(), helperCmd(t, "own-children"))
	got := map[string]int64{}
	for line := range strings.Lines(string(res.Stdout)) {
		f := strings.Fields(line)
		for i, v := range f[1:] {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				got[f[0]+strconv.Itoa(i)] = n
			}
		}
	}
	before, after, user, sys := got["before0"], got["after0"], got["burnt0"], got["burnt1"]
	if err != nil || len(got) != 4 || after < before || after-before >= int64(burnFor/2) || user+sys < int64(burnFor) {
		t.Errorf("a helper that read OwnCPU around a burn it waited for: %v, stdout %q, stderr %q, want before and after, after no less than before and under it plus %v, and the burn's user and system time together at least %v", err, res.Stdout, res.Stderr, burnFor/2, burnFor)
	}
}
