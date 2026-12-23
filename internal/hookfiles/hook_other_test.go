//go:build !windows

package hookfiles

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: a program is written under ForkLock, which package os does not give
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
	"github.com/birdtable/go-testkit"
)

// fake is a hatch that writes each call's arguments as a line to the file $HATCH_CALLS names, and exits
// with $HATCH_ARMED's code for hook armed, $HATCH_LEAK's for leak, and 0 for any other call. As hatch
// v0.14.0 does (internal/hook/arm.go, redirected and checkGlobal), hook armed first refuses with exit 2 and
// its own line when a variable whose name begins GIT_CONFIG, in any case, is set, but GIT_CONFIG_NOSYSTEM
// and a GIT_CONFIG_GLOBAL that names the null device or an absolute path; hatch also reads that path's file,
// which this fake does not.
const fake = `#!/bin/sh
printf '%s\n' "$*" >> "$HATCH_CALLS"
case "$1 ${2:-}" in
"hook armed")
  v=$(env | grep -i -o '^GIT_CONFIG[^=]*' | grep -v -i -x -e GIT_CONFIG_NOSYSTEM -e GIT_CONFIG_GLOBAL | head -n 1 || true)
  if [ -n "$v" ]; then
    echo "hatch hook armed: refused: $v is set: it could point git at another repository or another config, so what armed reads or writes is not this clone's: unset it" >&2
    exit 2
  fi
  g=$(env | grep -i -m 1 '^GIT_CONFIG_GLOBAL=' | cut -d = -f 2- || true)
  case "$g" in ""|/*) ;; *)
    echo "hatch hook armed: refused: GIT_CONFIG_GLOBAL names \"$g\", which is not an absolute path: unset it, or name a file outside the work tree that git can read and that sets no hook and includes no file" >&2
    exit 2 ;;
  esac
  exit "${HATCH_ARMED:-0}" ;;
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
// hatch beside it when withHatch, and returns the folder. Each file is written under syscall.ForkLock,
// held for reading from its open to its close, which no fork of this process starts within: a child
// another test forked meanwhile would hold it open for writing until its own exec, and a hook that
// starts it in that time fails `text file busy` on Linux.
func install(t *testing.T, withHatch bool) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, body []byte) {
		syscall.ForkLock.RLock()
		err := os.WriteFile(filepath.Join(dir, name), body, 0o755)
		syscall.ForkLock.RUnlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range kept() {
		body, err := os.ReadFile(filepath.Join(root, "hooks", name))
		if err != nil {
			t.Fatal(err)
		}
		write(name, body)
	}
	if withHatch {
		write("hatch", []byte(fake))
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
// git repository, with env added, and returns what it did. git init runs under GIT_CONFIG_GLOBAL and
// GIT_CONFIG_NOSYSTEM; the hook runs with no GIT_CONFIG variable but what env adds, since hatch hook armed
// refuses one, and under testkit.Main's own home, so it reads no config of the person's. testkit.Clean keeps
// the GIT_CONFIG_GLOBAL testkit.Isolate sets, so each variable whose name begins GIT_CONFIG, in any case, as
// hatch matches it, is dropped from the hook's environment here.
func run(t *testing.T, dir, name string, env []string, args ...string) ran {
	t.Helper()
	clean := testkit.Clean(os.Environ())
	repo := t.TempDir()
	initEnv := append(slices.Clone(clean), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if r := start(t, testkit.GitPath(t), repo, initEnv, "init", "-q", repo); r.Code != 0 {
		t.Fatalf("git init exited %d: %s", r.Code, r.Stderr)
	}
	calls := filepath.Join(t.TempDir(), "calls")
	hookEnv := slices.DeleteFunc(slices.Clone(clean), func(kv string) bool {
		return strings.HasPrefix(strings.ToUpper(kv), "GIT_CONFIG")
	})
	environ := append(append(hookEnv, "HATCH_CALLS="+calls), env...)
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
	return "hook pre-push --remote=" + remote + " --url=" + url +
		" --sources hooks/pre-push,hooks/pre-push-tier,tools/hatch.mod,tools/hatch.sum" +
		" --keep HATCH_ALLOW_HOOKS,GRAGAS_NAMES_FILE --timeout 100s -- sh "
}

// pinned is the hatch version tools/hatch.mod pins, read from its require line.
func pinned(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(root, "tools", "hatch.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(body)) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "github.com/birdtable/hatch" && strings.HasPrefix(f[1], "v") {
			return f[1]
		}
	}
	t.Fatal("tools/hatch.mod requires no github.com/birdtable/hatch version")
	return ""
}

// What it costs when this fails: a push to a remote named --tier, or to any remote, runs leak and fmt,
// or nothing, without the armed check and the hook runner, so a clone armed with no hooks or pin of
// main's, or a pushed tree the runner would refuse, pushes as checked; or an unarmed clone pushes; or a
// remote named --tools=x reaches hatch's flag parser and runs an sh from the pushed tree in place of the
// tier; or a push hatch hook armed refuses for a variable is blamed on an unarmed clone; or the arm
// advice names a hatch other than the one tools/hatch.mod pins, so it installs a hatch that still refuses.
func TestPrePushRunsTheArmedCheckAndTheRunnerWhateverTheRemote(t *testing.T) {
	t.Parallel()
	const url = "https://example.invalid/go-proc.git"
	const flag = "which hatch would read as a flag of its own: refused"
	const refused = "pre-push: hatch hook armed refused, for the reason hatch gives on the line above"
	arm := "go run github.com/birdtable/hatch/cmd/hatch@" + pinned(t) + " hook arm"
	for _, c := range []struct {
		name      string
		withHatch bool
		env       []string
		remote    string
		url       string
		code      int
		calls     []string
		said      []string
	}{
		{"a remote named --tools=x", true, nil, "--tools=x", url, 2, nil, []string{"argument --tools=x begins with -, " + flag}},
		{"a remote named --tier", true, nil, "--tier", url, 2, nil, []string{"argument --tier begins with -, " + flag}},
		{"a url that begins with -", true, nil, "origin", "-x", 2, nil, []string{"argument -x begins with -, " + flag}},
		{"a remote named origin", true, nil, "origin", url, 0, []string{"hook armed", runner("origin", url)}, nil},
		{"no hatch beside it", false, nil, "origin", url, 2, nil, []string{"no armed hatch is beside this hook", "push again: " + arm}},
		{"a clone hatch does not call armed", true, []string{"HATCH_ARMED=1"}, "origin", url, 2, []string{"hook armed"},
			[]string{refused, "not armed with origin/main's hooks and pin, arm it, then push again: " + arm}},
		{"a push under the credential rule's GIT_CONFIG_GLOBAL and GIT_CONFIG_NOSYSTEM", true,
			[]string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}, "origin", url, 0,
			[]string{"hook armed", runner("origin", url)}, nil},
		{"a push under GIT_CONFIG_GLOBAL", true, []string{"GIT_CONFIG_GLOBAL=git.cfg", "GIT_CONFIG_NOSYSTEM=1"}, "origin", url, 2,
			[]string{"hook armed"}, []string{"hatch hook armed: refused: GIT_CONFIG_", refused}},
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
			for _, said := range c.said {
				if !strings.Contains(r.stderr, said) {
					t.Errorf("stderr is %q, and want it to say %q", r.stderr, said)
				}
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
