package memory_test

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// procfsPackages is the packages of github.com/prometheus/procfs the Linux build takes: procfs and
// the internal packages it imports.
func procfsPackages() []string {
	return []string{
		"github.com/prometheus/procfs",
		"github.com/prometheus/procfs/internal/fs",
		"github.com/prometheus/procfs/internal/parsers",
	}
}

// TestTheBuildImportsTheStandardLibraryAndXSysAndOnLinuxProcfs: for macOS and Windows, `go list
// -deps` of the package names no os/exec and no package outside the standard library but
// golang.org/x/sys, so neither github.com/ebitengine/purego nor github.com/shirou/gopsutil. For
// Linux it names procfs and its internal packages besides, and still no os/exec. The test runs go
// through proc, as the package's own code never could.
//
// What it costs when this fails: a program that imports memory to read its memory starts programs,
// takes over the runtime's cgo hooks (gopsutil's macOS build does, by purego), or pulls in a module
// the package's rules do not allow, without a line of its own saying so.
func TestTheBuildImportsTheStandardLibraryAndXSysAndOnLinuxProcfs(t *testing.T) {
	t.Parallel()
	gocmd := goCommand(t)
	for _, goos := range []string{"darwin", "linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
			defer cancel()
			res, err := proc.Run(ctx, proc.Cmd{
				Path:      gocmd,
				Args:      []string{"list", "-deps", "-f", "{{.ImportPath}} {{.Standard}}", "."},
				Env:       append(os.Environ(), "GOOS="+goos, "CGO_ENABLED=0"),
				Timeout:   2 * time.Minute,
				MaxOutput: 1 << 20,
				Drain:     10 * time.Second,
			})
			if err != nil || res.Code != 0 {
				t.Fatalf("go list: code %d, %v\n%s", res.Code, err, res.Stderr)
			}
			var allowed []string
			if goos == "linux" {
				allowed = procfsPackages()
			}
			bad, saw := foreign(res.Stdout, allowed)
			if len(bad) > 0 {
				t.Errorf("GOOS=%s: the package imports %q", goos, bad)
			}
			if goos == "linux" && !slices.Contains(saw, "github.com/prometheus/procfs") {
				t.Errorf("GOOS=linux: the package does not import procfs; the list read is not memory's")
			}
		})
	}
}

// foreign is each package of go list's output, "<import path> <standard>", that is os/exec or is
// outside the standard library, golang.org/x/sys, this one and allowed; saw is every package named.
func foreign(out []byte, allowed []string) (bad, saw []string) {
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 2 {
			bad = append(bad, sc.Text())
			continue
		}
		path, std := f[0], f[1]
		saw = append(saw, path)
		switch {
		case path == "os/exec":
			bad = append(bad, path)
		case std == "true", strings.HasPrefix(path, "golang.org/x/sys/"),
			path == "github.com/birdtable/go-proc/memory", slices.Contains(allowed, path):
		default:
			bad = append(bad, path)
		}
	}
	return bad, saw
}

// TestForeignNamesWhatTheBuildMayNotTake: foreign passes the standard library, x/sys, memory and
// the allowed, and names os/exec, purego and gopsutil.
//
// What it costs when this fails: the build test above passes a macOS build that links purego.
func TestForeignNamesWhatTheBuildMayNotTake(t *testing.T) {
	t.Parallel()
	out := []byte("errors true\ngolang.org/x/sys/unix false\ngithub.com/birdtable/go-proc/memory false\n" +
		"github.com/prometheus/procfs false\nos/exec true\ngithub.com/ebitengine/purego false\n" +
		"github.com/shirou/gopsutil/v4/mem false\n")
	bad, saw := foreign(out, procfsPackages())
	want := []string{"os/exec", "github.com/ebitengine/purego", "github.com/shirou/gopsutil/v4/mem"}
	if !slices.Equal(bad, want) || len(saw) != 7 {
		t.Errorf("foreign = %q, saw %d; want %q, saw 7", bad, len(saw), want)
	}
	if bad, _ := foreign(out[:bytes.Index(out, []byte("github.com/prometheus"))], nil); len(bad) != 0 {
		t.Errorf("foreign names %q of the standard library, x/sys and memory", bad)
	}
}

// goCommand is the go command that runs the test, by its full path and file name, goExe: go
// test puts its GOROOT's bin first in a test's PATH (Go 1.19), so a test that runs go runs the
// same one.
func goCommand(t *testing.T) string {
	t.Helper()
	path, _ := os.LookupEnv("PATH")
	dirs := filepath.SplitList(path)
	if len(dirs) == 0 || !filepath.IsAbs(dirs[0]) {
		t.Fatalf("PATH %q does not start with go's bin folder", path)
	}
	return filepath.Join(dirs[0], goExe)
}
