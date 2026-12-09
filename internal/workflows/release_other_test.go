//go:build !windows

package workflows

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
	"github.com/birdtable/go-testkit"
)

// TestTheReleaseTierRefusesACommitNotOnMain runs release-tier.yml's on-main step in a clone whose
// main has two commits, with a branch off main's first, and wants it to pass a commit on main,
// main's head or one behind it, and to refuse the branch's commit and a sha the clone does not hold.
// A pull request's run tests its head merged with main as main stood, so off main a head's tree can
// be a tree no suite ran on, and the tier, which takes a green run at that tree as its proof, would
// be green for it.
//
// What it costs when this fails: the tier is green at a commit whose tree no test run tested, and a
// tag made on that proof ships what no suite ran.
func TestTheReleaseTierRefusesACommitNotOnMain(t *testing.T) {
	t.Parallel()
	script := stepScript(t, releaseYML, "  tier:", "      - name: the sha is on main")
	repo := t.TempDir()
	env := append(testkit.Clean(os.Environ()),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	git(t, repo, env, "init", "-q", "-b", "main", repo)
	commit := func(name string) string {
		t.Helper()
		write(t, repo, map[string]string{name: name + "\n"})
		git(t, repo, env, "add", ".")
		git(t, repo, env, "commit", "-q", "-m", name)
		return rev(t, repo, env, "HEAD")
	}
	first := commit("first")
	git(t, repo, env, "switch", "-q", "-c", "behind")
	off := commit("off")
	git(t, repo, env, "switch", "-q", "main")
	head := commit("second")
	git(t, repo, env, "update-ref", "refs/remotes/origin/main", head)

	for _, c := range []struct {
		name, sha string
		on        bool
	}{
		{"main's head", head, true},
		{"a commit behind main's head", first, true},
		{"a commit off main", off, false},
		{"a sha the clone does not hold", strings.Repeat("0", 40), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// env is clipped, so each row's append copies it and no two rows write its spare capacity.
			r, err := proc.Run(t.Context(), proc.Cmd{
				Path:      bash,
				Args:      []string{"--noprofile", "--norc", "-eo", "pipefail", "-c", script},
				Dir:       repo,
				Env:       append(slices.Clip(env), "SHA="+c.sha, "GITHUB_STEP_SUMMARY="+filepath.Join(t.TempDir(), "summary")),
				Timeout:   time.Minute,
				MaxOutput: 1 << 20,
			})
			if err != nil {
				t.Fatalf("the on-main step: %v", err)
			}
			if passed := r.Code == 0; passed != c.on {
				t.Errorf("%s: the on-main step exited %d, and wants it to pass %t; it printed %q", c.name, r.Code, c.on, r.Stdout)
			}
			if !c.on && !strings.Contains(string(r.Stdout), "is not on main, so the tier does not run") {
				t.Errorf("%s: the on-main step printed %q, and wants it to say why it refused", c.name, r.Stdout)
			}
		})
	}
}

// rev returns the full sha git names for ref in repo, and fails t unless git exits 0.
func rev(t *testing.T, repo string, env []string, ref string) string {
	t.Helper()
	r, err := proc.Run(t.Context(), proc.Cmd{
		Path:      testkit.GitPath(t),
		Args:      []string{"rev-parse", ref},
		Dir:       repo,
		Env:       env,
		Timeout:   time.Minute,
		MaxOutput: 1 << 20,
	})
	if err != nil || r.Code != 0 {
		t.Fatalf("git rev-parse %s: %v, exit %d: %s", ref, err, r.Code, r.Stderr)
	}
	return strings.TrimSpace(string(r.Stdout))
}
