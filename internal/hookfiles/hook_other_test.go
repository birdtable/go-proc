//go:build !windows

package hookfiles

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
	"github.com/birdtable/go-testkit"
)

// fake is a hatch that writes each call's arguments as a line to the file $HATCH_CALLS names, and exits
// with $HATCH_ARMED's code for hook armed, $HATCH_LEAK's for leak, and 0 for any other call.
const fake = `#!/bin/sh
printf '%s\n' "$*" >> "$HATCH_CALLS"
case "$1 ${2:-}" in
"hook armed") exit "${HATCH_ARMED:-0}" ;;
"leak "*) exit "${HATCH_LEAK:-0}" ;;
esac
exit 0
`

// callLeak and callFmt are pre-push-tier's two calls of the hatch beside it.
const (
	callLeak = "leak --names-list-env GRAGAS_NAMES_FILE"
	callFmt  = "fmt"
)

// install copies the module's hooks folder into a fresh folder, as hatch hook arm does, with the fake
// hatch beside it when withHatch, and returns the folder.
func install(t *testing.T, withHatch bool) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range kept() {
		body, err := os.ReadFile(filepath.Join(root, "hooks", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if withHatch {
		if err := os.WriteFile(filepath.Join(dir, "hatch"), []byte(fake), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// ran is what one run of a hook file did: the fake hatch's calls, in order, its stderr and its exit code.
type ran struct {
	calls  []string
	stderr string
	code   int
}

// start runs path with args under proc, in dir, with env, and fails t on a run that did not end with an
// exit code.
func start(t *testing.T, path, dir string, env []string, args ...string) proc.Result {
	t.Helper()
	r, err := proc.Run(t.Context(), proc.Cmd{
		Path:      path,
		Args:      args,
		Dir:       dir,
		Env:       env,
		Timeout:   time.Minute,
		MaxOutput: 1 << 20,
	})
	if err != nil {
		t.Fatalf("%s %s: %v: %s", path, strings.Join(args, " "), err, r.Stderr)
	}
	return r
}

// run runs sh on the file name of the install dir with args, as git runs a hook, at the top of a fresh
// git repository, with env added, and returns what it did.
func run(t *testing.T, dir, name string, env []string, args ...string) ran {
	t.Helper()
	environ := append(testkit.Clean(os.Environ()), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	repo := t.TempDir()
	if r := start(t, testkit.GitPath(t), repo, environ, "init", "-q", repo); r.Code != 0 {
		t.Fatalf("git init exited %d: %s", r.Code, r.Stderr)
	}
	calls := filepath.Join(t.TempDir(), "calls")
	environ = append(append(environ, "HATCH_CALLS="+calls), env...)
	r := start(t, "/bin/sh", repo, environ, append([]string{filepath.Join(dir, name)}, args...)...)
	out := ran{stderr: string(r.Stderr), code: r.Code}
	body, err := os.ReadFile(calls)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if len(body) > 0 {
		out.calls = strings.Split(strings.TrimSuffix(string(body), "\n"), "\n")
	}
	return out
}

// runner is the hook runner's call for a push to remote at url, up to the path of pre-push-tier, which
// is the install's.
func runner(remote, url string) string {
	return "hook pre-push " + remote + " " + url +
		" --sources hooks/pre-push,hooks/pre-push-tier,tools/hatch.mod,tools/hatch.sum" +
		" --keep HATCH_ALLOW_HOOKS,GRAGAS_NAMES_FILE --timeout 100s -- sh "
}

// What it costs when this fails: a push to a remote named --tier, or to any remote, runs leak and fmt,
// or nothing, without the armed check and the hook runner, so a clone armed with no hooks or pin of
// main's, or a pushed tree the runner would refuse, pushes as checked; or an unarmed clone pushes; or a
// remote named --tools=x reaches hatch's flag parser and runs an sh from the pushed tree in place of the
// tier.
func TestPrePushRunsTheArmedCheckAndTheRunnerWhateverTheRemote(t *testing.T) {
	t.Parallel()
	const url = "https://example.invalid/go-proc.git"
	const flag = "which hatch would read as a flag of its own: refused"
	for _, c := range []struct {
		name      string
		withHatch bool
		env       []string
		remote    string
		url       string
		code      int
		calls     []string
		said      string
	}{
		{"a remote named --tools=x", true, nil, "--tools=x", url, 2, nil, "argument --tools=x begins with -, " + flag},
		{"a remote named --tier", true, nil, "--tier", url, 2, nil, "argument --tier begins with -, " + flag},
		{"a url that begins with -", true, nil, "origin", "-x", 2, nil, "argument -x begins with -, " + flag},
		{"a remote named origin", true, nil, "origin", url, 0, []string{"hook armed", runner("origin", url)}, ""},
		{"no hatch beside it", false, nil, "origin", url, 2, nil, "no armed hatch is beside this hook"},
		{"a clone hatch does not call armed", true, []string{"HATCH_ARMED=1"}, "origin", url, 2, []string{"hook armed"},
			"this clone is not armed with origin/main's hooks and pin"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := run(t, install(t, c.withHatch), hook, c.env, c.remote, c.url)
			if r.code != c.code {
				t.Errorf("pre-push exited %d, and want %d: %s", r.code, c.code, r.stderr)
			}
			if len(r.calls) != len(c.calls) {
				t.Fatalf("hatch was called %q, and want %q", r.calls, c.calls)
			}
			for i, want := range c.calls {
				got := r.calls[i]
				if strings.HasPrefix(want, "hook pre-push ") {
					if !strings.HasPrefix(got, want) || !strings.HasSuffix(got, "/"+tier) {
						t.Errorf("call %d is %q, and want %q and the install's %s", i, got, want, tier)
					}
				} else if got != want {
					t.Errorf("call %d is %q, and want %q", i, got, want)
				}
			}
			if !strings.Contains(r.stderr, c.said) {
				t.Errorf("stderr is %q, and want it to say %q", r.stderr, c.said)
			}
		})
	}
}

// What it costs when this fails: the push's runner runs a tier that checks less than leak and gofmt, or
// runs gofmt and passes after leak refused.
func TestPrePushTierRunsLeakThenFmt(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		env   []string
		red   bool
		calls []string
	}{
		{"leak passes", nil, false, []string{callLeak, callFmt}},
		{"leak refuses", []string{"HATCH_LEAK=1"}, true, []string{callLeak}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := run(t, install(t, true), tier, c.env)
			if (r.code != 0) != c.red {
				t.Errorf("pre-push-tier exited %d, and want red %v: %s", r.code, c.red, r.stderr)
			}
			if !slices.Equal(r.calls, c.calls) {
				t.Errorf("hatch was called %q, and want %q", r.calls, c.calls)
			}
		})
	}
}
