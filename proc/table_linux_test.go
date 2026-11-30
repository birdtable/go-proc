package proc

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestStartOfTicksAreStatsTwentySecondField: StartOf of this test binary and of pid 1 gives Ticks,
// and true, equal to the twenty-second field of its /proc/<pid>/stat, as Table's Born does.
//
// What it costs when this fails: a caller that matches a process by its start against what ps or
// another reader of /proc gives finds another, and takes the process for one that took its pid.
func TestStartOfTicksAreStatsTwentySecondField(t *testing.T) {
	t.Parallel()
	procs, err := Table()
	if err != nil {
		t.Fatal(err)
	}
	for _, pid := range []int{os.Getpid(), 1} {
		born, err := StartOf(pid)
		if err != nil {
			t.Fatalf("StartOf(%d): %v", pid, err)
		}
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			t.Fatal(err)
		}
		fields := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
		if len(fields) < 20 {
			t.Fatalf("the stat of %d: %q", pid, b)
		}
		want, err := strconv.ParseUint(fields[19], 10, 64)
		if err != nil {
			t.Fatalf("the stat of %d: %q: %v", pid, b, err)
		}
		ticks, ok := born.Ticks()
		listed, listedOK := procs[pid].Born.Ticks()
		if !ok || ticks != want || !listedOK || listed != want {
			t.Errorf("StartOf(%d).Ticks() = %d, %v, and Table's %d, %v; want stat's twenty-second field, %d", pid, ticks, ok, listed, listedOK, want)
		}
	}
}
