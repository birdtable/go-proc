package proc

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestStartOfIsWhatPsGivesToTheSecond: StartOf of this test binary and of launchd, pid 1, read
// to the second in UTC in ps's lstart layout, is what `TZ=UTC ps -o lstart= -p <pid>` prints.
//
// What it costs when this fails: a caller that matches a process by StartOf against what ps or
// Activity Monitor shows finds another start, and takes the process for one that took its pid.
func TestStartOfIsWhatPsGivesToTheSecond(t *testing.T) {
	t.Parallel()
	for _, pid := range []int{os.Getpid(), 1} {
		born, err := StartOf(pid)
		if err != nil {
			t.Fatalf("StartOf(%d): %v", pid, err)
		}
		res, err := Run(t.Context(), Cmd{Path: "/bin/ps", Args: []string{"-o", "lstart=", "-p", strconv.Itoa(pid)}, Env: []string{"TZ=UTC"}, Dir: t.TempDir(), Timeout: longEnough, MaxOutput: 1 << 10, Drain: drainWait})
		if err != nil || res.Code != 0 {
			t.Fatalf("ps of %d: %v, Code %d, stderr %q", pid, err, res.Code, res.Stderr)
		}
		got := born.Time().UTC().Truncate(time.Second).Format("Mon Jan _2 15:04:05 2006")
		if want := strings.Join(strings.Fields(string(res.Stdout)), " "); strings.Join(strings.Fields(got), " ") != want {
			t.Errorf("StartOf(%d) is %q to the second, ps's lstart %q", pid, got, want)
		}
	}
}

// TestTableGivesAnotherUsersFiguresAsNotReadNotANumber: to a caller not root, launchd, pid 1, is
// in Table with its parent and start, and its resident set and CPU time not read: each 0, its
// Read false, as #512's PeakRead says no reading. As root, both are read.
//
// What it costs when this fails: a caller that sums or sorts Table's figures counts a figure
// macOS refused as a size or a time the process held.
func TestTableGivesAnotherUsersFiguresAsNotReadNotANumber(t *testing.T) {
	t.Parallel()
	procs, err := Table()
	if err != nil {
		t.Fatalf("Table: %v", err)
	}
	p, ok := procs[1]
	switch {
	case !ok || p.Born == (Born{}):
		t.Fatalf("Table holds launchd as %+v, %v; want it with its start", p, ok)
	case os.Geteuid() == 0:
		if !p.ResidentRead || p.Resident <= 0 || !p.CPURead {
			t.Errorf("launchd in Table, as root: %+v; want both figures read", p)
		}
	case p.ResidentRead || p.Resident != 0 || p.CPURead || p.CPU != 0:
		t.Errorf("launchd in Table, to a caller not root: %+v; want Resident and CPU 0, neither read", p)
	}
}

// pid1Owner is the uid that owns PID 1, launchd, as `ps -o uid= -p 1` prints it.
func pid1Owner(t *testing.T) int {
	t.Helper()
	res, err := Run(t.Context(), Cmd{Path: "/bin/ps", Args: []string{"-o", "uid=", "-p", "1"}, Dir: t.TempDir(), Timeout: longEnough, MaxOutput: 1 << 10, Drain: drainWait})
	if err != nil || res.Code != 0 {
		t.Fatalf("PID 1's owner, by ps: %v, Code %d, stderr %q", err, res.Code, res.Stderr)
	}
	uid, err := strconv.Atoi(strings.TrimSpace(string(res.Stdout)))
	if err != nil {
		t.Fatalf("PID 1's owner: ps printed %q, not a uid", res.Stdout)
	}
	return uid
}
