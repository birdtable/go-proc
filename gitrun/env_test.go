package gitrun

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-testkit/fake"

	"github.com/birdtable/go-proc/gitenv"
	"github.com/birdtable/go-proc/proc"
)

// TestTheEnvironmentIsBare: git is handed gitenv.Env of the system's part (proc.SystemEnv) with
// GIT_GRAFT_FILE the null device, LC_ALL=C, GIT_ALLOW_PROTOCOL naming no transport,
// GIT_NO_LAZY_FETCH=1, and GIT_EDITOR and GIT_SEQUENCE_EDITOR the null device, and what the
// system's start adds to every child,
// whatever this process holds: a GIT_DIR in any letter case, an index, a work tree, a configuration
// override, a home or a variable of the process's own never reach it.
//
// What it costs when this fails: run from a hook, gitrun's git acts on the hook's GIT_DIR and
// GIT_INDEX_FILE; a GIT_CONFIG_PARAMETERS sets core.hooksPath back; the caller's tokens reach git.
func TestTheEnvironmentIsBare(t *testing.T) {
	// serial: t.Setenv, which the variables of the process under test are
	// The stand-in is built first: go finds its module cache by the home planted below.
	path := standIn(t, fake.PrintEnv())
	for _, name := range []string{"GIT_DIR", "Git_Dir", "GIT_INDEX_FILE", "git_work_tree", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "HOME", "LC_ALL", "GITRUN_TEST_LEAK"} {
		t.Setenv(name, "/elsewhere/.git")
	}
	g := newGit(t, path, &runs{})
	out, err := g.Run(t.Context(), t.TempDir(), revParse(), Input{}, value(t, Rev(), "main"))
	if err != nil {
		t.Fatal(err)
	}
	got := lines(out)
	system := proc.SystemEnv()
	want := slices.DeleteFunc(addedByTheStart(t, path), func(kv string) bool {
		return slices.ContainsFunc(system, func(s string) bool { return strings.EqualFold(envKey(s), envKey(kv)) })
	})
	want = append(want, gitenv.Env(system, "GIT_GRAFT_FILE="+os.DevNull, "LC_ALL=C", "GIT_ALLOW_PROTOCOL=-",
		"GIT_NO_LAZY_FETCH=1", "GIT_EDITOR="+os.DevNull, "GIT_SEQUENCE_EDITOR="+os.DevNull)...)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("git's environment differs from the bare one: %s", envDiff(got, want))
	}
	for _, kv := range got {
		if n := strings.ToUpper(envKey(kv)); n == "GITRUN_TEST_LEAK" || n == "GIT_DIR" || n == "HOME" {
			t.Errorf("git was handed %s", n)
		}
	}
}

// addedByTheStart is what the system's start adds to a child handed no environment: the stand-in at
// path, which prints its environment, run by proc with none.
func addedByTheStart(t *testing.T, path string) []string {
	t.Helper()
	res, err := proc.Run(t.Context(), proc.Cmd{Path: path, Env: []string{}, Timeout: time.Minute, MaxOutput: 1 << 20, Drain: drain})
	if err != nil || res.Code != 0 {
		t.Fatalf("the stand-in with no environment: code %d, %v", res.Code, err)
	}
	return lines(res.Stdout)
}

// lines is out split at its line ends; none when it is empty.
func lines(out []byte) []string {
	if len(out) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n"), "\n")
}

// envKey is the variable an environment entry sets: what comes before its first =, past a leading =
// that Windows keeps on its drive entries.
func envKey(kv string) string {
	start := 0
	if strings.HasPrefix(kv, "=") {
		start = 1
	}
	if i := strings.IndexByte(kv[start:], '='); i >= 0 {
		return kv[:start+i]
	}
	return kv
}

// envDiff says how got differs from want by name alone, so no failure prints a value the
// environment holds.
func envDiff(got, want []string) string {
	values := func(env []string) map[string][]string {
		m := map[string][]string{}
		for _, kv := range env {
			m[envKey(kv)] = append(m[envKey(kv)], kv)
		}
		return m
	}
	g, w := values(got), values(want)
	var missing, extra, changed []string
	for name, kvs := range w {
		switch v, ok := g[name]; {
		case !ok:
			missing = append(missing, name)
		case !slices.Equal(v, kvs):
			changed = append(changed, name)
		}
	}
	for name := range g {
		if _, ok := w[name]; !ok {
			extra = append(extra, name)
		}
	}
	slices.Sort(missing)
	slices.Sort(extra)
	slices.Sort(changed)
	return fmt.Sprintf("missing %q, extra %q, changed %q (%d entries, want %d)", missing, extra, changed, len(got), len(want))
}
