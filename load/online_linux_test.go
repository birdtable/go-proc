package load_test

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/load"
	"github.com/birdtable/go-proc/proc"
)

// TestOnlineCountsTheMachinesCPUsUnderATasksetOfOne: Online gives the count of CPUs that `getconf
// _NPROCESSORS_ONLN` prints, glibc's reading of /sys/devices/system/cpu/online; and the test
// binary, run as a helper under `taskset -c 0`, gets the same count from Online and 1 from
// runtime.NumCPU().
//
// What it costs when this fails: a program pinned to one CPU, or in a container's cpuset, reads
// its own share as the machine's and takes a load of 1 per CPU for a machine at its limit.
func TestOnlineCountsTheMachinesCPUsUnderATasksetOfOne(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	res, err := proc.Run(ctx, proc.Cmd{Path: "/usr/bin/getconf", Args: []string{"_NPROCESSORS_ONLN"}, Timeout: 30 * time.Second, MaxOutput: 4096, Drain: 10 * time.Second})
	if err != nil || res.Code != 0 {
		t.Fatalf("getconf _NPROCESSORS_ONLN: code %d, %v\n%s", res.Code, err, res.Stderr)
	}
	want := strings.TrimSpace(string(res.Stdout))
	if n, err := load.Online(); err != nil || strconv.Itoa(n) != want {
		t.Fatalf("Online() = %d, %v; getconf _NPROCESSORS_ONLN prints %s", n, err, want)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	res, err = proc.Run(ctx, proc.Cmd{Path: "/usr/bin/taskset", Args: []string{"-c", "0", self, helperOnline, want}, Timeout: 30 * time.Second, MaxOutput: 1 << 16, Drain: 10 * time.Second})
	switch {
	case err != nil:
		t.Fatalf("taskset -c 0 helper: %v\n%s", err, res.Stderr)
	case res.Code == helperOnlineDiffers:
		t.Fatalf("under taskset -c 0, Online() does not give the %s CPUs getconf prints", want)
	case res.Code == helperNumCPUNotOne:
		t.Fatal("under taskset -c 0, runtime.NumCPU() is not 1: the taskset did not hold, so the row proves nothing")
	case res.Code != helperAgrees:
		t.Fatalf("taskset -c 0 helper: code %d\n%s", res.Code, res.Stderr)
	}
}
