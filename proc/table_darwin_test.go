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
