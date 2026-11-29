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

// TestAVerbThatCanWriteRunsOnlyWithWrites: without Writes, a subcommand off gitrun's read-only list,
// every config but gitrun's own closed verbs word for word, rev-list with --output or
// --show-signature, ls-files with --modified, cat-file with --filters, whole, cut short or with =,
// ls-files with -m alone or in a cluster, and a word or
// a slot's fixed text holding %G, %(signature or %(*signature, are ErrUnknownVerb, and git is not
// started; each read-only subcommand, and gitrun's own config verb, runs without it, and each
// refused verb runs with Writes and a hooks folder, after the one version read a Writes verb's
// first run takes.
//
// What it costs when this fails: a caller's update-ref, tag or read-tree without Writes runs with
// no core.hooksPath, and the repository's reference-transaction or post-index-change hook runs a
// program of the repository's choosing; config -z a.b c --get sets a.b; rev-list --output empties
// a file of the caller's; ls-files -m runs the clean filter the repository's attributes name; a
// read checks a signature with whatever program the repository names.
func TestAVerbThatCanWriteRunsOnlyWithWrites(t *testing.T) {
	t.Parallel()
	var refused []Verb
	for _, sub := range subcommands() {
		if !slices.Contains(reads(), sub) {
			refused = append(refused, Verb{Name: sub, Args: words(sub), Max: maxStdout})
		}
	}
	verb := func(sub string, args ...Arg) Verb {
		return Verb{Name: sub, Args: append([]Arg{Word(sub)}, args...), Max: maxStdout}
	}
	refused = append(refused,
		verb("config", Word("-z"), Word("a.b"), Word("c"), Word("--get")),
		verb("config", Word("--type=bool"), Word("a.b"), Word("true"), Word("--get")),
		verb("config", Word("a.b"), Word("c"), Word("--get")),
		verb("config", Word("--list")),
		verb("config", Word("--get"), Word("a.b")),
		verb("config", Word("-z"), Word("--get-regexp"), Word(`^user\.`)),
		verb("config", Word("-z"), Word("--get-regexp"), Word(`^(extensions\.partialclone|remote\..+\.(promisor|partialclonefilter))$`), Word("x")),
		verb("config", Word("-z"), Word("--get-regexp"), Word(`^(extensions\.partialclone|remote\..+\.promisor)$`)),
		verb("config", Word("-z"), Word("--get-regexp"), Slot(Rev())),
		verb("rev-list", Word("--output=x"), Word("HEAD")),
		verb("rev-list", Word("--output"), Word("x"), Word("HEAD")),
		verb("rev-list", Word("--out"), Word("x"), Word("HEAD")),
		verb("rev-list", Joined("--output=", Path()), Word("HEAD")),
		verb("rev-list", Joined("--o", Rev()), Word("HEAD")),
		verb("rev-list", Joined("--outp", Rev()), Word("HEAD")),
		verb("rev-list", Word("--show-signature"), Word("HEAD")),
		verb("rev-list", Word("--show-sig"), Word("HEAD")),
		verb("rev-list", Joined("--sh", Rev()), Word("HEAD")),
		verb("rev-list", Word("--format=%G?"), Word("HEAD")),
		verb("rev-list", Word("--pretty=format:%H %GG"), Word("HEAD")),
		verb("rev-list", Joined("--format=%G", Rev()), Word("HEAD")),
		verb("for-each-ref", Word("--format=%(signature)")),
		verb("for-each-ref", Word("--format=%(signature:key)")),
		verb("for-each-ref", Joined("--format=%(signature", Rev())),
		verb("for-each-ref", Word("--format=%(*signature)")),
		verb("for-each-ref", Word("--format=%(*signature:grade)")),
		verb("for-each-ref", Joined("--format=%(*signature", Rev())),
		verb("ls-files", Word("-m")),
		verb("ls-files", Word("-dm")),
		verb("ls-files", Word("-mz")),
		verb("ls-files", Word("--modified")),
		verb("ls-files", Word("--mod")),
		verb("ls-files", Joined("-d", Rev())),
		verb("ls-files", Joined("--modi", Rev())),
		verb("cat-file", Word("--batch"), Word("--filters")),
		verb("cat-file", Word("--filt"), Word("HEAD:a")),
		verb("cat-file", Joined("--f", Rev()), Word("HEAD:a")),
	)
	allowed := []Verb{
		{Name: "config-promisor", Args: verbPromisor().Args, Max: maxStdout},
		verb("rev-list", Word("--objects"), Word("--"), Slot(Rev())),
		verb("rev-list", Joined("^", Rev())),
		verb("rev-list", Word("--format=%H %P %g"), Word("HEAD")),
		verb("cat-file", Word("--batch-check"), Word("--follow-symlinks")),
		verb("cat-file", Joined("HEAD:", Rev())),
		verb("for-each-ref", Joined("--format=", Rev())),
		verb("for-each-ref", Word("--format=%(refname) %(objectname)")),
		verb("ls-files", Word("-sz")),
		verb("ls-files", Word("--deleted")),
		verb("ls-files", Word("--format=%(path)")),
	}
	for _, sub := range reads() {
		allowed = append(allowed, Verb{Name: sub, Args: words(sub), Max: maxStdout})
	}
	vals := func(v Verb) []Value {
		var out []Value
		for _, a := range v.Args {
			switch {
			case !a.slot:
			case a.kind == Path():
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
	if got, want := len(r.list()), 1+len(refused)+len(allowed); got != want {
		t.Errorf("%d runs were seen, want %d, the version read and one for each verb that runs", got, want)
	}
}

// TestAProgramTheRepositoryNamesForItselfIsRefusedForEveryVerb: cat-file with --textconv and tag
// with --trailer, whole, cut short or with =, or at a slot a value could complete to one, are
// ErrUnknownVerb with Writes and without, and git is not started.
//
// What it costs when this fails: cat-file --textconv runs the program the repository's
// diff.<driver>.textconv names for a path its attributes give that driver, and tag --trailer runs
// the shell line its trailer.<key>.cmd names; each key's name is the repository's own, so no pin of
// gitrun's can stand over it, and a Writes verb runs more than filters and a transport's program.
func TestAProgramTheRepositoryNamesForItselfIsRefusedForEveryVerb(t *testing.T) {
	t.Parallel()
	verb := func(sub string, args ...Arg) Verb {
		return Verb{Name: sub, Args: append([]Arg{Word(sub)}, args...), Max: maxStdout}
	}
	path, log := logged(t)
	r := &runs{}
	g := newGit(t, path, r)
	hooks := Input{Hooks: value(t, Path(), t.TempDir())}
	for _, c := range []struct {
		v    Verb
		vals []Value
	}{
		{verb("cat-file", Word("--textconv"), Word("HEAD:a")), nil},
		{verb("cat-file", Word("--text"), Word("HEAD:a")), nil},
		{verb("cat-file", Word("--te"), Word("HEAD:a")), nil},
		{verb("cat-file", Word("--t"), Word("HEAD:a")), nil},
		{verb("cat-file", Word("--batch"), Word("--textconv")), nil},
		{verb("cat-file", Joined("--tex", Rev()), Word("HEAD:a")), []Value{value(t, Rev(), "tconv")}},
		{verb("tag", Word("-a"), Word("-m"), Word("x"), Word("--trailer"), Word("a=b"), Word("v1")), nil},
		{verb("tag", Word("-a"), Word("-m"), Word("x"), Word("--trailer=a=b"), Word("v1")), nil},
		{verb("tag", Word("-a"), Word("-m"), Word("x"), Word("--trai"), Word("a=b"), Word("v1")), nil},
		{verb("tag", Word("-a"), Word("-m"), Word("x"), Joined("--tr", Rev()), Word("v1")), []Value{value(t, Rev(), "ailer=a")}},
	} {
		if _, err := g.Run(t.Context(), t.TempDir(), c.v, Input{}, c.vals...); !errors.Is(err, ErrUnknownVerb) {
			t.Errorf("%q without Writes: %v, want ErrUnknownVerb", argText(c.v), err)
		}
		c.v.Writes = true
		if _, err := g.Run(t.Context(), t.TempDir(), c.v, hooks, c.vals...); !errors.Is(err, ErrUnknownVerb) {
			t.Errorf("%q with Writes: %v, want ErrUnknownVerb", argText(c.v), err)
		}
	}
	startedNothing(t, "a program the repository names for itself", log, r)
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
	fetch := writes("fetch", "fetch", "--quiet", ".", "+HEAD:refs/heads/fetched")
	fetch.Transports = []string{"file"}
	verbs := []Verb{
		writes("update-ref", "update-ref", "refs/heads/probe", "HEAD"),
		writes("tag", "tag", "probe", "HEAD"),
		fetch,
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
