//go:build darwin

package sandbox

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestOnMacOSABlockInsideAnotherKindOfBlockIsRefusedAndRunsNothing: the system sandbox starts
// inside another only with the same profile, so Run and RunHolding behind RunSignals, and
// RunSignals behind Run, are ErrNoBlock from the dry run, saying the program is not run, and the
// program leaves no file. Behind one block each program runs, the control.
//
// It goes red when the dry run's exit code is not read: the caller has then become a sandbox that
// exits 71, and nothing says ErrNoBlock.
//
// What it costs when this fails: a tool that blocks the network, run behind a caller that confined
// its signals, reads the system's refusal as its program's own failure.
func TestOnMacOSABlockInsideAnotherKindOfBlockIsRefusedAndRunsNothing(t *testing.T) {
	t.Parallel()
	rows := []struct {
		calls []string
		runs  bool
	}{
		{[]string{callSignals}, true},
		{[]string{callRun}, true},
		{[]string{callSignals, callRun}, false},
		{[]string{callSignals, callHolding}, false},
		{[]string{callRun, callSignals}, false},
	}
	for _, r := range rows {
		claim := strings.Join(r.calls, ", and inside it ")
		wrote := filepath.Join(t.TempDir(), "wrote")
		code, said := ranBehind(t, r.calls, "writes", wrote)
		_, err := os.Stat(wrote)
		switch {
		case r.runs && (code != 0 || err != nil):
			t.Errorf("%s: exit %d: %s, and the program's file: %v; want it run", claim, code, said, err)
		case !r.runs && (code != signalsNoBlock || !strings.Contains(said, "did not set the profile in its dry run")):
			t.Errorf("%s: exit %d: %s; want exit %d, ErrNoBlock from the dry run", claim, code, said, signalsNoBlock)
		case !r.runs && !errors.Is(err, fs.ErrNotExist):
			t.Errorf("%s: the program ran, or its file cannot be told: %v", claim, err)
		}
	}
	if len(rows) != 5 {
		t.Fatalf("ran %d rows, want 5", len(rows))
	}
}

// TestOnMacOSRunAndRunHoldingCloseSignalsToAProcessOutside: signal 0 to this test's process is EPERM
// from a program behind Run and behind RunHolding, as Check's Block says, and each program ends its
// own child and a grandchild in its own session. With no block the signal is allowed, the control.
//
// It goes red when the signal clauses are missing from the profile of either.
//
// What it costs when this fails: a program with the network closed ends the account's other
// processes, where Check said it cannot.
func TestOnMacOSRunAndRunHoldingCloseSignalsToAProcessOutside(t *testing.T) {
	t.Parallel()
	outside := strconv.Itoa(os.Getpid())
	if code, said := ranBehind(t, nil, "signal0", outside); code != 0 {
		t.Errorf("with no block: exit %d: %s; want it allowed, or the row proves nothing", code, said)
	}
	for _, call := range []string{callRun, callHolding} {
		if code, said := ranBehind(t, []string{call}, "signal0", outside); code != actDenied {
			t.Errorf("%s: exit %d: %s; want exit %d, EPERM", call, code, said, actDenied)
		}
		if code, said := ranBehind(t, []string{call}, "ends"); code != 0 {
			t.Errorf("%s, a program that ends its own: exit %d: %s; want both ended", call, code, said)
		}
	}
}
