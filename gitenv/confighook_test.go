package gitenv_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/gitenv"
)

// A hook the folder's configuration names, hook.<name>.command for the event hook.<name>.event
// names, does not run under ReadArgs: not for post-index-change, which diff and describe --dirty
// fire when they write back a stat-dirty index and write-tree when it writes back the index's tree
// of a staged file, and not for reference-transaction, which update-ref fires. The control is the
// same run with ReadArgs' hook pins taken out, where git 2.54 and later run the program; on an
// older git, which runs no such hook, the test skips.
//
// What it costs when this fails: a read of a folder that is not the caller's runs a program that
// folder's configuration names, with the caller's own rights, on git 2.54 and later.
func TestAHookTheConfigurationNamesDoesNotRunUnderReadArgs(t *testing.T) {
	t.Parallel()
	if major, minor := gitVersion(t); major < 2 || major == 2 && minor < 54 {
		t.Skipf("git %d.%d runs no hook its configuration names", major, minor)
	}
	ran := 0
	for _, tc := range []struct {
		name, event string
		args        []string
	}{
		{"diff", "post-index-change", []string{"diff"}},
		{"describe --dirty", "post-index-change", []string{"describe", "--dirty"}},
		{"write-tree", "post-index-change", []string{"write-tree"}},
		{"update-ref", "reference-transaction", []string{"update-ref", "refs/heads/probe", "HEAD"}},
	} {
		for _, control := range []bool{true, false} {
			ran++
			dir, marker := configuredHook(t, tc.event)
			args := gitenv.ReadArgs(dir, tc.args...)
			if control {
				args = withoutHookPins(args)
			}
			out, err := gitIn(t, gitenv.Env(os.Environ(), who()...), args...)
			if err != nil {
				t.Errorf("%s (control %v): git failed: %v\n%s", tc.name, control, err, out)
			}
			if _, statErr := os.Stat(marker); (statErr == nil) != control {
				t.Errorf("%s on %s (control %v): the program ran %v, want %v\n%q\n%s", tc.name, tc.event, control, statErr == nil, control, args, out)
			}
		}
	}
	if ran != 8 {
		t.Fatalf("ran %d of 8 runs", ran)
	}
}

// configuredHook is a repository of its own with one commit, an annotated tag, a staged new file
// and a tracked file whose times no longer match the index, whose configuration names a hook for
// event: a program that leaves the marker whose path it gives when git runs it.
func configuredHook(t *testing.T, event string) (dir, marker string) {
	t.Helper()
	prog, marker := program(t)
	dir = repo(t, "a.txt")
	setup(t, "-C", dir, "tag", "-a", "-m", "v1", "v1")
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b.txt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setup(t, "-C", dir, "add", "b.txt")
	setup(t, "-C", dir, "config", "hook.probe.command", "'"+filepath.ToSlash(prog)+"'")
	setup(t, "-C", dir, "config", "hook.probe.event", event)
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "a.txt"), past, past); err != nil {
		t.Fatal(err)
	}
	return dir, marker
}

// withoutHookPins is args with every -c pair that sets core.hooksPath or a hook.* key taken out.
func withoutHookPins(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" && i+1 < len(args) {
			if key := strings.ToLower(args[i+1]); strings.HasPrefix(key, "core.hookspath=") || strings.HasPrefix(key, "hook.") {
				i++
				continue
			}
		}
		out = append(out, args[i])
	}
	return out
}

// gitVersion is the major and minor version of the git of the machine.
func gitVersion(t *testing.T) (major, minor int) {
	t.Helper()
	out, err := gitIn(t, gitenv.Env(os.Environ()), "--version")
	fields := strings.Fields(out)
	if err != nil || len(fields) < 3 || fields[0] != "git" {
		t.Fatalf("git --version: %v\n%s", err, out)
	}
	parts := strings.SplitN(fields[2], ".", 3)
	if len(parts) < 2 {
		t.Fatalf("git --version gave %q", out)
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		t.Fatalf("git --version gave %q", out)
	}
	return major, minor
}
