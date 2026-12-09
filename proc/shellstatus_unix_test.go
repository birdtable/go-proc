//go:build unix

package proc

import (
	"os"
	"testing"
	"time"
)

// TestShellStatusIsAShellsAnswerForAnExitATermAndAKill: /bin/sh run by Run and by Foreground that
// exits 3, sends itself SIGTERM, or sends itself SIGKILL reads ShellStatus 3, 143 and 137, what a
// POSIX shell reports for each, beside End EndExited and EndSignal.
//
// What it costs when this fails: a caller that exits with its program's status, as a foreground
// runner does, gives its own caller another number than the shell would, or asserts syscall.Signal
// itself to make one.
func TestShellStatusIsAShellsAnswerForAnExitATermAndAKill(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		script string
		end    EndKind
		want   int
	}{{"exit 3", EndExited, 3}, {"kill -TERM $$", EndSignal, 143}, {"kill -KILL $$", EndSignal, 137}} {
		res, err := Run(t.Context(), Cmd{Path: "/bin/sh", Args: []string{"-c", c.script}, Timeout: time.Minute, MaxOutput: 1 << 10})
		if res.End != c.end || res.ShellStatus() != c.want {
			t.Errorf("Run of sh -c %q: %v, End %q, Code %d, ShellStatus %d, want %q and %d", c.script, err, res.End, res.Code, res.ShellStatus(), c.end, c.want)
		}
		fore, err := Foreground(t.Context(), Fore{Path: "/bin/sh", Args: []string{"-c", c.script}, Forward: []os.Signal{}})
		if fore.End != c.end || fore.ShellStatus() != c.want {
			t.Errorf("Foreground of sh -c %q: %v, End %q, Code %d, ShellStatus %d, want %q and %d", c.script, err, fore.End, fore.Code, fore.ShellStatus(), c.end, c.want)
		}
	}
}
