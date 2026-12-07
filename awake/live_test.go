//go:build live

package awake

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// holds is the system's own list of sleep holds, read by its own tool; named, what in it names any
// hold for pid; and idle, what names one for pid that blocks idle sleep, the hold Hold takes. On
// Windows, powercfg /requests needs an administrator, as CI's runner is.
func holds(t *testing.T, pid int) (list string, named, idle *regexp.Regexp) {
	t.Helper()
	var c proc.Cmd
	p := strconv.Itoa(pid)
	switch runtime.GOOS { //nolint:forbidigo // arch.ports.1: each system's list of holds is its own tool's
	case "darwin":
		// An assertion's line, then its Details line: caffeinate -w names the pid there.
		c = proc.Cmd{Path: "/usr/bin/pmset", Args: []string{"-g", "assertions"}}
		named = regexp.MustCompile(`on behalf of Process ID ` + p + `\b`)
		idle = regexp.MustCompile(`PreventUserIdleSystemSleep named: .*\n\s*Details: caffeinate asserting on behalf of Process ID ` + p + `\b`)
	case "linux":
		// One line a hold: who, uid, user, pid, comm, what, why, mode.
		c = proc.Cmd{Path: "/usr/bin/systemd-inhibit", Args: []string{"--list", "--no-pager", "--no-legend"}}
		named = regexp.MustCompile(`pid ` + p + ` runs`)
		idle = regexp.MustCompile(`(?m)\ssleep:idle\s+pid ` + p + ` runs\s+block\s*$`)
	case "windows":
		// A heading a kind of request, SYSTEM: among them, then its requests, then a blank line. A
		// line may end \r\n or \r\r\n, so a blank line is one that starts with \r or \n, and the
		// match keeps to SYSTEM's own lines, never a later heading's.
		c = proc.Cmd{Path: filepath.Join(os.Getenv("SystemRoot"), "System32", "powercfg.exe"), Args: []string{"/requests"}}
		named = regexp.MustCompile(`pid ` + p + ` runs`)
		idle = regexp.MustCompile(`(?m)^SYSTEM:\r*\n(?:[^\r\n].*\n)*?[^\r\n].*pid ` + p + ` runs`)
	default:
		t.Fatalf("no list of holds on %s", runtime.GOOS) //nolint:forbidigo // arch.ports.1: the message names the system that has no list
	}
	c.Timeout, c.MaxOutput = time.Minute, 1<<20
	res, err := proc.Run(t.Context(), c)
	out := string(res.Stdout) + string(res.Stderr)
	if err != nil {
		t.Fatalf("%s: %v", c.Path, err)
	}
	if res.Code != 0 {
		t.Fatalf("%s exited %d: %s", c.Path, res.Code, out)
	}
	return out, named, idle
}

// listed reads the list until it names pid's hold against idle sleep (want true) or names no hold
// for pid (want false), or fails t after tries reads.
func listed(t *testing.T, pid int, want bool) {
	t.Helper()
	var list string
	var named, idle *regexp.Regexp
	for range tries / 10 {
		list, named, idle = holds(t, pid)
		if want && idle.MatchString(list) || !want && !named.MatchString(list) {
			return
		}
		time.Sleep(100 * time.Millisecond) //nolint:forbidigo // tests.isolation.6: the system's list signals no change, so it is read again, a count of reads
	}
	if want {
		t.Fatalf("the system's list has no hold against idle sleep for pid %d (%s); the list:\n%s", pid, idle, list)
	}
	t.Fatalf("the system's list still names a hold for pid %d (%s); the list:\n%s", pid, named, list)
}

func TestAHoldIsInTheSystemsOwnListUntilItsRelease(t *testing.T) { //nolint:paralleltest // serial: it reads the system's own list of holds, which a parallel hold adds to
	pid, _ := running(t)
	listed(t, pid, false)
	release, err := Hold(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	listed(t, pid, true)
	if err := release(); err != nil {
		t.Errorf("release = %v, want nil", err)
	}
	listed(t, pid, false)
}

func TestAHoldLeavesTheSystemsOwnListAtThePidsEnd(t *testing.T) { //nolint:paralleltest // serial: it reads the system's own list of holds, which a parallel hold adds to
	pid, end := running(t)
	release, err := Hold(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	listed(t, pid, true)
	end()
	listed(t, pid, false)
	if err := release(); err != nil {
		t.Errorf("release = %v, want nil", err)
	}
}
