//go:build unix && !linux

package proc

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestTheReaperGoesOnOnlyWhileItKnowsItsGroupIsThere: the reaper sends another SIGKILL after one
// answered yes, and after a failed one whose ask, a signal 0, is answered yes or "operation not
// permitted" in either case; "no such process" in either case, words in no known form and no words end
// it, with no SIGKILL after. The shell's kill is planted and sends nothing: it writes a line for each
// SIGKILL, and the row holds their count. The group is a number no process has.
//
// What it costs when this fails: on macOS a process forked as the reaper's kills land runs on once
// the caller is dead, with nobody left to end it; or the reaper goes on killing a number that a
// stranger's group may hold.
func TestTheReaperGoesOnOnlyWhileItKnowsItsGroupIsThere(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		yes   int    // the first SIGKILLs, answered yes; each later one fails
		asked int    // the last SIGKILL whose ask is answered by ask; a later ask is "No such process"
		ask   string // the shell's words for the ask's answer
		kills int    // the SIGKILLs sent in all
	}{
		"held up":                        {yes: 150, kills: 151},
		"operation not permitted":        {asked: 4, ask: `echo "kill: (5) - Operation not permitted" >&2; return 1`, kills: 5},
		"operation not permitted, lower": {asked: 4, ask: `echo "kill: kill -5 failed: operation not permitted" >&2; return 1`, kills: 5},
		"the ask answered yes":           {asked: 4, ask: `return 0`, kills: 5},
		"no such process":                {asked: 4, ask: `echo "kill: (5) - No such process" >&2; return 1`, kills: 1},
		"no such process, lower":         {asked: 4, ask: `echo "kill: kill -5 failed: no such process" >&2; return 1`, kills: 1},
		"words in no known form":         {asked: 4, ask: `echo "kill: 5: refused" >&2; return 1`, kills: 1},
		"no words":                       {asked: 4, ask: `return 1`, kills: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sent := filepath.Join(t.TempDir(), "sent")
			ask := c.ask
			if ask == "" {
				ask = "return 1"
			}
			planted := fmt.Sprintf(`kill() { if [ "$2" = KILL ]; then echo >>'%s'; [ "$n" -le %d ]; return; fi; if [ "$n" -le %d ]; then %s; fi; echo "kill: (5) - No such process" >&2; return 1; }; `, sent, c.yes, c.asked, ask)
			l, err := newLifeline([]string{"/bin/sh", "-c", planted + reaperScript}, false)
			if err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(l.give(math.MaxInt32), l.release(false)); err != nil {
				t.Fatal(err)
			}
			lines, err := os.ReadFile(sent)
			if err != nil {
				t.Fatal(err)
			}
			if len(lines) != c.kills {
				t.Errorf("the reaper sent %d SIGKILLs, want %d", len(lines), c.kills)
			}
		})
	}
}

// TestTheReaperOfAGroupAlreadyGoneEndsAtOnce: the reaper, with the system's own shell and kill, is
// given a group's number no process can have, and is over within 3s, where kills that go on to their
// bound take 5s at least. So what the system says of a group that is gone is not read as one there.
//
// What it costs when this fails: every reaper whose caller died lives on for seconds after its group
// is gone, killing by a number that another group may take.
func TestTheReaperOfAGroupAlreadyGoneEndsAtOnce(t *testing.T) {
	t.Parallel()
	if took := reaperTook(t, math.MaxInt32); took >= 3*time.Second {
		t.Errorf("the reaper of a group already gone was over after %v, want under 3s", took)
	}
}

// reaperTook is how long a reaper started as Run starts one takes to end, given the group pgid and
// then its pipe's end with no word.
func reaperTook(t *testing.T, pgid int) time.Duration {
	t.Helper()
	l, err := newLifeline(reaperArgv(), false)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := errors.Join(l.give(pgid), l.release(false)); err != nil {
		t.Fatal(err)
	}
	return time.Since(start)
}
