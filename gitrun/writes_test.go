package gitrun

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/birdtable/go-proc/gitenv/gittest"
)

// TestAVerbThatCanWriteRunsOnlyWithWrites: a subcommand off gitrun's read-only list, and a config
// that is not one read action with only -z, --null and --type= beside it, is ErrUnknownVerb
// without Writes, and git is not started; each read-only subcommand, and each read form of config,
// runs without it, and each refused verb runs with Writes and a hooks folder.
//
// What it costs when this fails: a caller's update-ref, tag or read-tree without Writes runs with
// no core.hooksPath, and the repository's reference-transaction or post-index-change hook runs a
// program of the repository's choosing.
func TestAVerbThatCanWriteRunsOnlyWithWrites(t *testing.T) {
	t.Parallel()
	var refused []Verb
	for _, sub := range subcommands() {
		if sub != "config" && !slices.Contains(reads(), sub) {
			refused = append(refused, Verb{Name: sub, Args: words(sub), Max: maxStdout})
		}
	}
	config := func(args ...Arg) Verb {
		return Verb{Name: "config", Args: append([]Arg{Word("config")}, args...), Max: maxStdout}
	}
	refused = append(refused,
		config(),
		config(Word("user.name")),
		config(Word("set"), Word("user.name"), Word("x")),
		config(Word("unset"), Word("user.name")),
		config(Word("--add"), Word("user.name"), Word("x")),
		config(Word("--ad"), Word("user.name"), Word("x")),
		config(Word("--get"), Word("--unset"), Word("user.name")),
		config(Word("--get"), Word("--get-all"), Word("user.name")),
		config(Word("-z")),
		config(Word("-f"), Word("x"), Word("--get"), Word("user.name")),
		config(Word("--get"), Joined("--file=", Path())),
		config(Joined("--get", Rev())),
	)
	allowed := []Verb{
		config(Word("--list")),
		config(Word("-l")),
		config(Word("-z"), Word("--get-regexp"), Word(`^user\.`)),
		config(Word("--type=bool"), Word("--get"), Word("core.fileMode")),
		config(Joined("--type=", NewKind("type", func(string) error { return nil }, nil)), Word("--null"), Word("--get-all"), Word("a.b")),
	}
	for _, sub := range reads() {
		allowed = append(allowed, Verb{Name: sub, Args: words(sub), Max: maxStdout})
	}
	vals := func(v Verb) []Value {
		var out []Value
		for _, a := range v.Args {
			switch {
			case !a.slot:
			case a.kind.custom != nil:
				out = append(out, value(t, a.kind, "bool"))
			case a.pre == "--file=":
				out = append(out, value(t, Path(), t.TempDir()))
			default:
				out = append(out, value(t, Rev(), "main"))
			}
		}
		return out
	}
	path, log := logged(t)
	r := &runs{}
	g := newGit(t, path, r)
	dir := t.TempDir()
	for _, v := range refused {
		if _, err := g.Run(t.Context(), dir, v, Input{}, vals(v)...); !errors.Is(err, ErrUnknownVerb) {
			t.Errorf("%q without Writes: %v, want ErrUnknownVerb", argText(v), err)
		}
	}
	startedNothing(t, "a verb that can write, without Writes", log, r)
	hooks := Input{Hooks: value(t, Path(), t.TempDir())}
	for _, v := range refused {
		v.Writes = true
		if _, err := g.Run(t.Context(), dir, v, hooks, vals(v)...); err != nil {
			t.Errorf("%q with Writes: %v", argText(v), err)
		}
	}
	for _, v := range allowed {
		if _, err := g.Run(t.Context(), dir, v, Input{}, vals(v)...); err != nil {
			t.Errorf("%q without Writes: %v", argText(v), err)
		}
	}
	if got, want := len(r.list()), len(refused)+len(allowed); got != want {
		t.Errorf("%d runs were seen, want %d, one for each verb that runs", got, want)
	}
}

// TestUnderWritesNoHookOfTheRepositoryRuns: a real git, run through gitrun with Writes and an empty
// hooks folder, runs neither a hook in the repository's .git/hooks nor one in a folder its own
// core.hooksPath names, for each subcommand that runs one: update-ref, tag and fetch
// (reference-transaction), read-tree and update-index (post-index-change). Each hook does run when
// Input.Hooks is the folder that holds it, so the row would see one that ran.
//
// What it costs when this fails: a repository the caller does not own runs a program of its own
// choosing on the caller's account when the caller updates a ref or writes an index in it.
func TestUnderWritesNoHookOfTheRepositoryRuns(t *testing.T) {
	t.Parallel()
	g := newGit(t, gittest.GitPath(t), &runs{})
	writes := func(name string, args ...string) Verb {
		return Verb{Name: name, Args: words(args...), Max: maxStdout, Writes: true}
	}
	verbs := []Verb{
		writes("update-ref", "update-ref", "refs/heads/probe", "HEAD"),
		writes("tag", "tag", "probe", "HEAD"),
		writes("fetch", "fetch", "--quiet", ".", "+HEAD:refs/heads/fetched"),
		writes("read-tree", "read-tree", "HEAD"),
		writes("update-index", "update-index", "--force-write-index", "--refresh"),
	}
	for _, where := range []string{".git/hooks", "core.hooksPath"} {
		for _, v := range verbs {
			for _, own := range []bool{false, true} {
				repo := gittest.Repo(t, map[string]string{"a.txt": "a\n"}, nil)
				planted := filepath.Join(repo, ".git", "hooks")
				if where == "core.hooksPath" {
					planted = t.TempDir()
					plantConfig(t, repo, planted)
				}
				mark := filepath.Join(t.TempDir(), "ran")
				plantHooks(t, planted, mark)
				hooks := value(t, Path(), t.TempDir())
				if own {
					hooks = value(t, Path(), planted)
				}
				if _, err := g.Run(t.Context(), repo, v, Input{Hooks: hooks}); err != nil {
					t.Fatalf("%s, hooks in %s: %v", v.Name, where, err)
				}
				b, err := os.ReadFile(mark)
				if ran := err == nil; ran != own {
					t.Errorf("%s, hooks in %s, Input.Hooks the hooks' own folder %t: a hook ran %t (%q), want %t", v.Name, where, own, ran, b, own)
				}
			}
		}
	}
}

// plantHooks writes reference-transaction and post-index-change hooks in dir, each adding its name
// to mark.
func plantHooks(t *testing.T, dir, mark string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"reference-transaction", "post-index-change"} {
		body := fmt.Sprintf("#!/bin/sh\necho %s >> '%s'\n", name, filepath.ToSlash(mark))
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// plantConfig sets repo's own core.hooksPath to dir, in its .git/config.
func plantConfig(t *testing.T, repo, dir string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(repo, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(f, "[core]\n\thooksPath = %s\n", filepath.ToSlash(dir)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// argText is v's arguments as a failure names them: each word, and each slot as its fixed text
// before <kind>.
func argText(v Verb) string {
	out := make([]string, len(v.Args))
	for i, a := range v.Args {
		out[i] = a.word
		if a.slot {
			out[i] = a.pre + "<slot>"
		}
	}
	return strings.Join(out, " ")
}
