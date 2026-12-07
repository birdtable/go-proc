//go:build live

package awake

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// holds is the system's own list of sleep holds, read by its own tool, and the text in it that
// names a hold for pid. On Windows, powercfg /requests needs an administrator, as CI's runner is.
func holds(t *testing.T, pid int) (list, mark string) {
	t.Helper()
	var c proc.Cmd
	switch runtime.GOOS { //nolint:forbidigo // arch.ports.1: each system's list of holds is its own tool's
	case "darwin":
		c = proc.Cmd{Path: "/usr/bin/pmset", Args: []string{"-g", "assertions"}}
		mark = "on behalf of Process ID " + strconv.Itoa(pid)
	case "linux":
		c = proc.Cmd{Path: "/usr/bin/systemd-inhibit", Args: []string{"--list", "--no-pager", "--no-legend"}}
		mark = "pid " + strconv.Itoa(pid) + " runs"
	case "windows":
		c = proc.Cmd{Path: filepath.Join(os.Getenv("SystemRoot"), "System32", "powercfg.exe"), Args: []string{"/requests"}}
		mark = "pid " + strconv.Itoa(pid) + " runs"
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
	return out, mark
}

// listed reads the list until whether it names pid's hold is want, or fails t after tries reads.
func listed(t *testing.T, pid int, want bool) {
	t.Helper()
	var list, mark string
	for range tries / 10 {
		list, mark = holds(t, pid)
		if strings.Contains(list, mark) == want {
			return
		}
		time.Sleep(100 * time.Millisecond) //nolint:forbidigo // tests.isolation.6: the system's list signals no change, so it is read again, a count of reads
	}
	t.Fatalf("the system's list names %q: %v, want %v; the list:\n%s", mark, !want, want, list)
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
