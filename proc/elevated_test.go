package proc_test

import (
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// systemSays runs the system's own tool at path, by that path alone and through proc, and gives
// what it wrote to stdout; a run that fails or exits with a code other than 0 fails the test.
func systemSays(t *testing.T, path string, args ...string) string {
	t.Helper()
	res, err := proc.Run(t.Context(), proc.Cmd{Path: path, Args: args, Dir: proc.NeutralDir(), Timeout: time.Minute, MaxOutput: 1 << 20})
	if err != nil || res.Code != 0 {
		t.Fatalf("%s %q: exit %d, %v: %s%s", path, args, res.Code, err, res.Stdout, res.Stderr)
	}
	return string(res.Stdout)
}

// TestElevatedIsTheSystemsOwnAnswer: Elevated gives what the system's own tool says of the process
// (elevatedBySystem): on Unix whether id -u prints 0, and on Windows whether whoami /groups lists
// the token's mandatory label as High or System, an elevated token's. CI's runners hold both
// answers: Linux's and macOS's run the suite as a user who is not root, and Windows' as an
// administrator whose token is elevated.
//
// What it costs when this fails: a caller takes itself for root or elevated when it is not, and acts
// as the computer's administrator, or refuses work it may do.
func TestElevatedIsTheSystemsOwnAnswer(t *testing.T) {
	t.Parallel()
	if got, want := proc.Elevated(), elevatedBySystem(t); got != want {
		t.Errorf("Elevated() = %t; the system's own tool says %t", got, want)
	}
}
