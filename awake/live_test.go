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
// names a hold for pid. ok is false, with why, where the list cannot be read here.
func holds(t *testing.T, pid int) (list, mark string, ok bool, why string) {
	t.Helper()
	var c proc.Cmd
	switch runtime.GOOS {
	case "darwin":
		c = proc.Cmd{Path: "/usr/bin/pmset", Args: []string{"-g", "assertions"}}
		mark = "on behalf of Process ID " + strconv.Itoa(pid)
	case "linux":
		c = proc.Cmd{Path: inhibit, Args: []string{"--list", "--no-pager", "--no-legend"}}
		mark = "pid " + strconv.Itoa(pid) + " runs"
	case "windows":
		c = proc.Cmd{Path: filepath.Join(os.Getenv("SystemRoot"), "System32", "powercfg.exe"), Args: []string{"/requests"}}
		mark = "pid " + strconv.Itoa(pid) + " runs"
	default:
		t.Fatalf("no list of holds on %s", runtime.GOOS)
	}
	c.Timeout, c.MaxOutput = time.Minute, 1<<20
	res, err := proc.Run(t.Context(), c)
	out := string(res.Stdout) + string(res.Stderr)
	if err != nil {
		t.Fatalf("%s: %v", c.Path, err)
	}
	if runtime.GOOS == "windows" && res.Code != 0 && strings.Contains(strings.ToLower(out), "administrator") {
		return "", mark, false, "powercfg /requests needs an administrator: " + strings.TrimSpace(out)
	}
	if res.Code != 0 {
		t.Fatalf("%s exited %d: %s", c.Path, res.Code, out)
	}
	return out, mark, true, ""
}

// listed reads the list until whether it names pid's hold is want, or fails t after tries reads.
func listed(t *testing.T, pid int, want bool) {
	t.Helper()
	var list, mark string
	for range tries / 10 {
		var ok bool
		var why string
		list, mark, ok, why = holds(t, pid)
		if !ok {
			t.Skip(why)
		}
		if strings.Contains(list, mark) == want {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("the system's list names %q: %v, want %v; the list:\n%s", mark, !want, want, list)
}

func TestAHoldIsInTheSystemsOwnListUntilItsRelease(t *testing.T) {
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

func TestAHoldLeavesTheSystemsOwnListAtThePidsEnd(t *testing.T) {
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
