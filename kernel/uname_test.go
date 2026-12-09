//go:build darwin || linux

package kernel

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// uname is what `uname <flag>` prints, its newline cut, run by the test through proc: the package
// itself runs no program.
func uname(t *testing.T, flag string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	res, err := proc.Run(ctx, proc.Cmd{Path: "/usr/bin/uname", Args: []string{flag}, Timeout: 30 * time.Second, MaxOutput: 4096, Drain: 10 * time.Second})
	if err != nil || res.Code != 0 {
		t.Fatalf("uname %s: code %d, %v\n%s", flag, res.Code, err, res.Stderr)
	}
	return strings.TrimSuffix(string(res.Stdout), "\n")
}

// TestReadIsWhatUnamePrints: on Linux and macOS, Read's release is what uname -r prints and its
// version what uname -v prints, the system's own command reading the same uname(2).
//
// What it costs when this fails: a caller's release is not the one the machine's own tools and
// bug reports name, or its version is cut short, and a check of either is wrong.
func TestReadIsWhatUnamePrints(t *testing.T) {
	t.Parallel()
	k, err := Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if want := uname(t, "-r"); k.Release != want {
		t.Errorf("Read's release is %q, and uname -r prints %q", k.Release, want)
	}
	if want := uname(t, "-v"); k.Version != want {
		t.Errorf("Read's version is %q, and uname -v prints %q", k.Version, want)
	}
}
