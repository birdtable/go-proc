package load

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// TestOnlineIsHwLogicalcpu: Online gives what `sysctl -n hw.logicalcpu` prints.
//
// What it costs when this fails: a caller divides the load by another count than the machine's
// CPUs online, and holds its work at the wrong load.
func TestOnlineIsHwLogicalcpu(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	res, err := proc.Run(ctx, proc.Cmd{Path: "/usr/sbin/sysctl", Args: []string{"-n", "hw.logicalcpu"}, Timeout: 30 * time.Second, MaxOutput: 4096, Drain: 10 * time.Second})
	if err != nil || res.Code != 0 {
		t.Fatalf("sysctl -n hw.logicalcpu: code %d, %v\n%s", res.Code, err, res.Stderr)
	}
	want, err := strconv.Atoi(strings.TrimSpace(string(res.Stdout)))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := Online(); err != nil || n != want {
		t.Fatalf("Online() = %d, %v; sysctl -n hw.logicalcpu prints %d", n, err, want)
	}
}
