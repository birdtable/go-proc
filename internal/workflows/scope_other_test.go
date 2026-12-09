//go:build !windows

package workflows

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
	"github.com/birdtable/go-testkit"
)

// testYML and releaseYML are the test and release tier workflows, from this package's folder.
const (
	testYML    = "../../.github/workflows/test.yml"
	releaseYML = "../../.github/workflows/release-tier.yml"
)

// bash is the shell Actions runs a step's script in, given the options Actions gives a bash step where the test runs it.
const bash = "/bin/bash"

// stepScript returns the script of a step of a job in the workflow file, the job by its line and the
// step by the line that opens it, with the step's own indent taken off, and fails t when the job, the step
// or its script is not there as one block.
func stepScript(t *testing.T, file, job, step string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	at := slices.Index(lines, job)
	if at < 0 {
		t.Fatalf("%s has no line %q", file, job)
	}
	open := -1
	for i := at + 1; i < len(lines) && (lines[i] == "" || strings.HasPrefix(lines[i], "   ")); i++ {
		if lines[i] == step {
			open = i
			break
		}
	}
	if open < 0 {
		t.Fatalf("%s's %s job has no step %q", file, strings.TrimSpace(job), step)
	}
	const indent = "          "
	run := -1
	for i := open + 1; i < len(lines) && strings.HasPrefix(lines[i], "        "); i++ {
		if lines[i] == "        run: |" {
			run = i
			break
		}
	}
	if run < 0 {
		t.Fatalf("%s's step %q has no run: | block", file, step)
	}
	var script []string
	for _, l := range lines[run+1:] {
		if l != "" && !strings.HasPrefix(l, indent) {
			break
		}
		script = append(script, strings.TrimPrefix(l, indent))
	}
	if len(script) == 0 {
		t.Fatalf("%s's step %q has an empty script", file, step)
	}
	return strings.Join(script, "\n") + "\n"
}

// gitEnv is the environment of a test's git: no global or system config, a fixed author, and no auto
// maintenance. After a commit git starts `git maintenance run --auto --detach`, which forks into a
// session of its own while it still holds git's output, so proc.Run reads a process that left the
// run's tree still holding its output and fails the commit, now and then, as a busy runner is slow to
// let it go. maintenance.auto=false keeps git from starting it.
func gitEnv() []string {
	return append(testkit.Clean(os.Environ()),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=maintenance.auto", "GIT_CONFIG_VALUE_0=false",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
}

// git runs git with args in repo under env, and fails t unless it exits 0.
func git(t *testing.T, repo string, env []string, args ...string) {
	t.Helper()
	r, err := proc.Run(t.Context(), proc.Cmd{
		Path:      testkit.GitPath(t),
		Args:      args,
		Dir:       repo,
		Env:       env,
		Timeout:   time.Minute,
		MaxOutput: 1 << 20,
	})
	if err != nil || r.Code != 0 {
		t.Fatalf("git %s: %v, exit %d: %s", strings.Join(args, " "), err, r.Code, r.Stderr)
	}
}

// write writes each file of files, a path beneath repo to its text, making its folders.
func write(t *testing.T, repo string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestScopeSkipsTheJobsOnlyForAChangeToTheChangelogAlone runs scope's diff step as a pull request's
// run does, against the merge commit's first parent, for each row's change, and wants its code and
// live outputs. A file renamed out of code into .changes/ is a change to that code: git's rename
// detection, on by default, would print only the new name, so the step reads the diff with
// --no-renames, which prints both. A list of names past what a pipe holds is read as any other: a
// grep -q behind a pipe, under pipefail, would kill its writer with SIGPIPE and read as no code
// changed. A name git quotes, with a byte past ASCII or a quote, is read as it is, by -z. Images
// outside a testdata/ folder, the marks among them, skip the jobs as the changelog does; an image in
// a testdata/ folder, a code file renamed to an image, docs/ text and a file of docs/mark/ that is
// no image are code.
//
// What it costs when this fails: a pull request that adds a large tree, a test's image input, or a
// file under a live package with such a name, skips the jobs it needs, and its verdict is green with
// nothing run; or a pull request of images alone waits on every system's job for nothing.
func TestScopeSkipsTheJobsOnlyForAChangeToTheChangelogAlone(t *testing.T) {
	t.Parallel()
	script := stepScript(t, testYML, "  scope:", "      - id: diff")
	// The same text in every file, so git finds each move a rename.
	const text = "package x\n\n// one line of text long enough for git to call a moved copy of it a rename\n"
	base := map[string]string{
		"CHANGELOG.md":             "# Changelog\n",
		".changes/unreleased/a.md": text,
		"proc/x.go":                text,
		"service/x.go":             text,
	}
	for _, c := range []struct {
		name       string
		change     func(t *testing.T, repo string, env []string)
		code, live string
	}{
		{
			name: "the changelog alone",
			change: func(t *testing.T, repo string, env []string) {
				t.Helper()
				write(t, repo, map[string]string{"CHANGELOG.md": "# Changelog\n\nmore\n"})
				git(t, repo, env, "mv", ".changes/unreleased/a.md", ".changes/unreleased/b.md")
			},
			code: "false", live: "false",
		},
		{
			name: "a code file renamed into .changes/",
			change: func(t *testing.T, repo string, env []string) {
				t.Helper()
				git(t, repo, env, "mv", "proc/x.go", ".changes/unreleased/x.go")
			},
			code: "true", live: "false",
		},
		{
			name: "a file of service/ renamed into .changes/",
			change: func(t *testing.T, repo string, env []string) {
				t.Helper()
				git(t, repo, env, "mv", "service/x.go", ".changes/unreleased/x.go")
			},
			code: "true", live: "true",
		},
		{
			// 2400 names of 434 bytes, 1 MiB: many times the 64 KiB a pipe holds on Linux, so a
			// grep -q behind printf's pipe exits with printf still writing, on every run.
			name: "files of sandbox/ added, their names past 64 KiB",
			change: func(t *testing.T, repo string, _ []string) {
				t.Helper()
				dir, pad := strings.Repeat("d", 200), strings.Repeat("p", 200)
				files := make(map[string]string, 2400)
				for i := range 2400 {
					files[fmt.Sprintf("sandbox/generated/%s/file_%05d_%s.go", dir, i, pad)] = text
				}
				write(t, repo, files)
			},
			code: "true", live: "true",
		},
		{
			name: "a file of sandbox/ whose name git quotes",
			change: func(t *testing.T, repo string, _ []string) {
				t.Helper()
				write(t, repo, map[string]string{`sandbox/café "q".go`: text})
			},
			code: "true", live: "true",
		},
		{
			name: "a mark, and images outside testdata/, alone",
			change: func(t *testing.T, repo string, _ []string) {
				t.Helper()
				write(t, repo, map[string]string{
					"docs/mark/go-proc-light.svg": "<svg>more</svg>\n",
					"proc/a.png":                  "png\n",
					"b.jpg":                       "jpg\n",
					"proc/c.jpeg":                 "jpeg\n",
					"d.gif":                       "gif\n",
					"proc/e.webp":                 "webp\n",
				})
			},
			code: "false", live: "false",
		},
		{
			name: "a Go file of docs/mark/",
			change: func(t *testing.T, repo string, _ []string) {
				t.Helper()
				write(t, repo, map[string]string{"docs/mark/x.go": text})
			},
			code: "true", live: "false",
		},
		{
			name: "a code file renamed to an image",
			change: func(t *testing.T, repo string, env []string) {
				t.Helper()
				git(t, repo, env, "mv", "proc/x.go", "proc/x.png")
			},
			code: "true", live: "false",
		},
		{
			name: "an image in a testdata/ folder",
			change: func(t *testing.T, repo string, _ []string) {
				t.Helper()
				write(t, repo, map[string]string{"proc/testdata/a.png": "png\n"})
			},
			code: "true", live: "false",
		},
		{
			name: "a mark and a text file of docs/",
			change: func(t *testing.T, repo string, _ []string) {
				t.Helper()
				write(t, repo, map[string]string{"docs/mark/go-proc-light.svg": "<svg>more</svg>\n", "docs/x.md": "text\n"})
			},
			code: "true", live: "false",
		},
		{
			name: "a code file changed",
			change: func(t *testing.T, repo string, env []string) {
				t.Helper()
				write(t, repo, map[string]string{"proc/x.go": text + "// more\n"})
			},
			code: "true", live: "false",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			repo := t.TempDir()
			env := gitEnv()
			git(t, repo, env, "init", "-q", repo)
			write(t, repo, base)
			git(t, repo, env, "add", ".")
			git(t, repo, env, "commit", "-q", "-m", "base")
			c.change(t, repo, env)
			git(t, repo, env, "add", ".")
			git(t, repo, env, "commit", "-q", "-m", c.name)

			out := filepath.Join(t.TempDir(), "output")
			summary := filepath.Join(t.TempDir(), "summary")
			r, err := proc.Run(t.Context(), proc.Cmd{
				Path:      bash,
				Args:      []string{"--noprofile", "--norc", "-eo", "pipefail", "-c", script},
				Dir:       repo,
				Env:       append(env, "EVENT=pull_request", "GITHUB_OUTPUT="+out, "GITHUB_STEP_SUMMARY="+summary),
				Timeout:   time.Minute,
				MaxOutput: 1 << 20,
			})
			if err != nil || r.Code != 0 {
				t.Fatalf("scope's diff step: %v, exit %d: %s", err, r.Code, r.Stderr)
			}
			got, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			want := "code=" + c.code + "\nlive=" + c.live + "\n"
			if string(got) != want {
				t.Errorf("%s: scope's diff step wrote %q, want %q; it printed %q", c.name, got, want, r.Stdout)
			}
		})
	}
}
