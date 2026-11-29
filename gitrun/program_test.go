package gitrun

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/gitenv/gittest"
)

// TestNoRepositoryConfigurationStartsAProgramOrReachesARemote: a real git, run through gitrun in a
// repository whose configuration or attributes name a program that leaves a mark, never starts it
// and never reaches a remote, by each way a review found one could:
//   - a lazy fetch from a promisor remote, on a verb without Objects, named by
//     extensions.partialClone or by remote.<name>.partialclonefilter alone;
//   - a remote-object-info line on cat-file --batch-command's stdin;
//   - a -c include.path whose file sets core.hooksPath (refused);
//   - --help after the subcommand, or a value that writes it, with the repository's man viewer
//     (refused);
//   - a %G format atom, %(signature) or %(*signature) on a tag of a signed commit (refused without
//     Writes), and, under Writes, the
//     repository's gpg.program for a signed commit and for tag -s;
//   - ls-files -m with a clean filter in .git/info/attributes (refused without Writes);
//   - under Writes, the repository's core.editor for tag -a and config --edit;
//   - a bare repository's configuration in a folder the run starts in, which is not read.
//
// gitrun's promisor read, on a git from 2.38 to 2.43, finds a remote with a partialclonefilter
// alone.
//
// What it costs when this fails: a repository the caller does not own runs a program of its own
// choosing on the caller's account when the caller reads it, or makes the caller's git connect to
// a remote of its choosing.
func TestNoRepositoryConfigurationStartsAProgramOrReachesARemote(t *testing.T) {
	t.Parallel()
	git := gittest.GitPath(t)
	g := newGit(t, git, &runs{})
	hooks := func() Input { return Input{Hooks: value(t, Path(), t.TempDir())} }
	text := NewKind("text", func(string) error { return nil }, nil)
	verb := func(name string, args ...Arg) Verb { return Verb{Name: name, Args: args, Max: maxStdout} }
	writes := func(v Verb) Verb { v.Writes = true; return v }

	t.Run("a lazy fetch, on a verb without Objects", func(t *testing.T) {
		t.Parallel()
		for _, promisor := range []string{"[extensions]\n\tpartialClone = origin\n[remote \"origin\"]\n\tpromisor = true\n", "[remote \"origin\"]\n\tpartialclonefilter = blob:none\n"} {
			repo, prog, mark := planted(t)
			appendConfig(t, repo, "[core]\n\trepositoryformatversion = 1\n"+promisor+
				fmt.Sprintf("[remote \"origin\"]\n\turl = %s\n\tuploadpack = %s\n", slash(remote(t)), slash(prog)))
			_, err := g.Run(t.Context(), repo, verb("cat-file", Word("cat-file"), Word("-e"), Slot(OID())), Input{}, value(t, OID(), oid))
			noMark(t, fmt.Sprintf("cat-file -e of a missing object, %q", promisor), mark, err)
		}
	})

	t.Run("remote-object-info on cat-file --batch-command", func(t *testing.T) {
		t.Parallel()
		repo, prog, mark := planted(t)
		appendConfig(t, repo, fmt.Sprintf("[remote \"origin\"]\n\turl = %s\n\tuploadpack = %s\n", slash(remote(t)), slash(prog)))
		v := verb("cat-file", Word("cat-file"), Word("--batch-command"))
		v.Stdin = true
		_, err := g.Run(t.Context(), repo, v, Input{Stdin: []byte("remote-object-info origin " + oid + "\n")})
		noMark(t, "cat-file --batch-command, remote-object-info", mark, err)
	})

	t.Run("-c include.path", func(t *testing.T) {
		t.Parallel()
		repo, _, mark := planted(t)
		dir := t.TempDir()
		plantHooks(t, dir, mark)
		inc := filepath.Join(t.TempDir(), "inc")
		writeFile(t, inc, fmt.Sprintf("[core]\n\thooksPath = %s\n", slash(dir)), 0o600)
		v := writes(verb("update-ref", Word("-c"), Joined("include.path=", Path()), Word("update-ref"), Word("refs/heads/probe"), Word("HEAD")))
		_, err := g.Run(t.Context(), repo, v, hooks(), value(t, Path(), inc))
		refused(t, "update-ref with -c include.path", mark, err)
	})

	t.Run("help", func(t *testing.T) {
		t.Parallel()
		repo, prog, mark := planted(t)
		appendConfig(t, repo, fmt.Sprintf("[help]\n\tformat = man\n[man]\n\tviewer = probe\n[man \"probe\"]\n\tcmd = %s\n", slash(prog)))
		dash := NewKind("dash", func(string) error { return nil }, nil)
		for _, c := range []struct {
			v    Verb
			vals []Value
		}{
			{verb("rev-parse", Word("rev-parse"), Word("--help")), nil},
			{verb("version", Word("version"), Word("--help")), nil},
			{verb("cat-file", Word("cat-file"), Joined("--", dash)), []Value{value(t, dash, "help")}},
		} {
			_, err := g.Run(t.Context(), repo, c.v, Input{}, c.vals...)
			refused(t, argText(c.v), mark, err)
		}
	})

	t.Run("a signature's program", func(t *testing.T) {
		t.Parallel()
		repo, prog, mark := planted(t)
		appendConfig(t, repo, fmt.Sprintf("[gpg]\n\tprogram = %s\n", slash(prog)))
		signed := signedCommit(t, g, repo)
		annotated := writes(verb("tag", Word("-c"), Word("user.name=a"), Word("-c"), Word("user.email=a@b"), Word("tag"), Word("-a"), Word("-m"), Word("x"), Word("annotated"), Word(signed)))
		if _, err := g.Run(t.Context(), repo, annotated, hooks()); err != nil {
			t.Fatal(err)
		}
		for _, v := range []Verb{
			verb("rev-list", Word("rev-list"), Word("--format=%G?"), Word("-1"), Word(signed)),
			verb("rev-list", Word("rev-list"), Joined("--format=", text), Word("-1"), Word(signed)),
			verb("for-each-ref", Word("for-each-ref"), Word("--format=%(signature)"), Word("refs/heads/signed")),
			verb("for-each-ref", Word("for-each-ref"), Word("--format=%(*signature)"), Word("refs/tags/annotated")),
			verb("rev-list", Word("rev-list"), Word("--show-signature"), Word("-1"), Word(signed)),
		} {
			var vals []Value
			if v.Args[1].slot {
				vals = []Value{value(t, text, "%GG")}
			}
			_, err := g.Run(t.Context(), repo, v, Input{}, vals...)
			if !errors.Is(err, ErrUnknownVerb) && !errors.Is(err, ErrValue) {
				t.Errorf("%s without Writes: %v, want ErrUnknownVerb or ErrValue", argText(v), err)
			}
			_, err = g.Run(t.Context(), repo, writes(v), hooks(), vals...)
			noMark(t, argText(v)+" under Writes", mark, err)
		}
		v := writes(verb("tag", Word("-c"), Word("user.name=a"), Word("-c"), Word("user.email=a@b"), Word("tag"), Word("-s"), Word("-m"), Word("x"), Word("probe"), Word("HEAD")))
		_, err := g.Run(t.Context(), repo, v, hooks())
		noMark(t, "tag -s under Writes", mark, err)
		if err == nil {
			t.Error("tag -s under Writes made a tag, with no program to sign it")
		}
	})

	t.Run("ls-files -m and a clean filter", func(t *testing.T) {
		t.Parallel()
		repo, prog, mark := planted(t)
		appendConfig(t, repo, fmt.Sprintf("[filter \"probe\"]\n\tclean = %s\n", slash(prog)))
		writeFile(t, filepath.Join(repo, ".git", "info", "attributes"), "a.txt filter=probe\n", 0o600)
		later := time.Now().Add(time.Hour)
		if err := os.Chtimes(filepath.Join(repo, "a.txt"), later, later); err != nil {
			t.Fatal(err)
		}
		for _, w := range []string{"-m", "--modified", "-cm"} {
			v := verb("ls-files", Word("ls-files"), Word(w))
			_, err := g.Run(t.Context(), repo, v, Input{})
			refused(t, argText(v), mark, err)
		}
	})

	t.Run("an editor", func(t *testing.T) {
		t.Parallel()
		repo, prog, mark := planted(t)
		appendConfig(t, repo, fmt.Sprintf("[core]\n\teditor = %s\n[sequence]\n\teditor = %s\n", slash(prog), slash(prog)))
		for _, v := range []Verb{
			writes(verb("tag", Word("-c"), Word("user.name=a"), Word("-c"), Word("user.email=a@b"), Word("tag"), Word("-a"), Word("probe"), Word("HEAD"))),
			writes(verb("config", Word("config"), Word("--edit"))),
		} {
			_, err := g.Run(t.Context(), repo, v, hooks())
			noMark(t, argText(v)+" under Writes", mark, err)
			if _, ok := errors.AsType[*Exited](err); !ok {
				t.Errorf("%s under Writes: %v, want an *Exited, with no editor to run", argText(v), err)
			}
		}
	})

	t.Run("a bare repository in the folder", func(t *testing.T) {
		t.Parallel()
		_, prog, mark := planted(t)
		tree := t.TempDir()
		bare := filepath.Join(tree, "vendor", "x")
		v := writes(verb("init", Word("init"), Word("-q"), Word("--bare"), Slot(Path())))
		if err := os.MkdirAll(bare, 0o750); err != nil {
			t.Fatal(err)
		}
		if _, err := g.Run(t.Context(), tree, v, hooks(), value(t, Path(), bare)); err != nil {
			t.Fatalf("init --bare: %v", err)
		}
		appendConfig(t, bare, fmt.Sprintf("[core]\n\teditor = %s\n", slash(prog)))
		for _, v := range []Verb{
			verb("rev-parse", Word("rev-parse"), Word("--is-bare-repository")),
			writes(verb("config", Word("config"), Word("--edit"))),
		} {
			in := Input{}
			if v.Writes {
				in = hooks()
			}
			_, err := g.Run(t.Context(), bare, v, in)
			noMark(t, argText(v)+" in a bare repository", mark, err)
			if _, ok := errors.AsType[*Exited](err); !ok {
				t.Errorf("%s in a bare repository git found: %v, want an *Exited", argText(v), err)
			}
		}
	})

	t.Run("the promisor read finds a partialclonefilter", func(t *testing.T) {
		t.Parallel()
		repo, _, _ := planted(t)
		appendConfig(t, repo, "[remote \"origin\"]\n\tpartialclonefilter = blob:none\n")
		err := g.noPromisor(t.Context(), git, repo, version{major: 2, minor: 43, text: "2.43.0"})
		if nr, ok := errors.AsType[*NotReady](err); !ok || nr.Reason != PartialClone {
			t.Errorf("a remote with a partialclonefilter alone, on 2.43: %v, want NotReady PartialClone", err)
		}
	})
}

// TestATransportsVerbRunsWhatTheRepositoryNamesForItsTransport: the limit Transports' doc names, run.
// A real git's fetch over file, by a remote's URL, in a repository whose configuration has
// remote.<url>.uploadpack, runs that program, and -c cannot pin the key: a Verb setting it is
// ErrUnknownVerb (and were it let through, git takes the first uploadpack given, the
// repository's). So a Transports verb runs only in a repository its caller made and owns.
//
// What it costs when this fails: if the program stops running, the doc claims a limit git no
// longer has, and may be narrowed; if the -c is let through, a caller's -c sets a key that is no
// transport's setting.
func TestATransportsVerbRunsWhatTheRepositoryNamesForItsTransport(t *testing.T) {
	t.Parallel()
	g := newGit(t, gittest.GitPath(t), &runs{})
	text := NewKind("text", func(string) error { return nil }, nil)
	repo, prog, mark := planted(t)
	url := "file:///" + strings.TrimPrefix(slash(remote(t)), "/")
	appendConfig(t, repo, fmt.Sprintf("[remote %q]\n\tuploadpack = %s\n", url, slash(prog)))
	hooks := Input{Hooks: value(t, Path(), t.TempDir())}
	fetch := Verb{Name: "fetch", Args: []Arg{Word("fetch"), Slot(text), Word("HEAD")}, Max: maxStdout, Writes: true, Transports: []string{"file"}}

	pin := fetch
	pin.Args = append([]Arg{Word("-c"), Word("remote." + url + ".uploadpack=git-upload-pack")}, fetch.Args...)
	_, err := g.Run(t.Context(), repo, pin, hooks, value(t, text, url))
	refused(t, "fetch with -c remote.<url>.uploadpack", mark, err)

	_, err = g.Run(t.Context(), repo, fetch, hooks, value(t, text, url))
	if b, rerr := os.ReadFile(mark); rerr != nil {
		t.Errorf("fetch %s: the repository's remote.<url>.uploadpack did not run (the run gave %v); Transports' doc names a limit git no longer has", url, err)
	} else if !strings.Contains(string(b), "prog") {
		t.Errorf("fetch %s: the mark is %q, want the program's line", url, b)
	}
}

// planted is a repository of one file, a.txt, with a program beside it that adds a line to mark
// each time it runs, and fails.
func planted(t *testing.T) (repo, prog, mark string) {
	t.Helper()
	repo = gittest.Repo(t, map[string]string{"a.txt": "a\n"}, nil)
	dir := t.TempDir()
	prog, mark = filepath.Join(dir, "prog"), filepath.Join(dir, "mark")
	writeFile(t, prog, fmt.Sprintf("#!/bin/sh\necho \"$0 $*\" >> '%s'\nexec </dev/null\nexit 1\n", slash(mark)), 0o700)
	return repo, prog, mark
}

// remote is a repository a planted one names as its remote, by its local path.
func remote(t *testing.T) string {
	t.Helper()
	return gittest.Repo(t, map[string]string{"b.txt": "b\n"}, nil)
}

// signedCommit writes, in repo, a commit of HEAD's tree with a PGP signature no key made, which
// refs/heads/signed names, and is its id.
func signedCommit(t *testing.T, g *Git, repo string) string {
	t.Helper()
	tree, err := g.Run(t.Context(), repo, Verb{Name: "rev-parse", Args: words("rev-parse", "HEAD^{tree}"), Max: maxStdout}, Input{})
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("tree %s\nauthor a <a@b> 1 +0000\ncommitter a <a@b> 1 +0000\n"+
		"gpgsig -----BEGIN PGP SIGNATURE-----\n \n abc\n -----END PGP SIGNATURE-----\n\nsigned\n", strings.TrimSpace(string(tree)))
	hooks := Input{Hooks: value(t, Path(), t.TempDir())}
	hash := Verb{Name: "hash-object", Args: words("hash-object", "-t", "commit", "-w", "--stdin"), Max: maxStdout, Stdin: true, Writes: true}
	hooks.Stdin = []byte(body)
	out, err := g.Run(t.Context(), repo, hash, hooks)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(out))
	hooks.Stdin = nil
	ref := Verb{Name: "update-ref", Args: words("update-ref", "refs/heads/signed", id), Max: maxStdout, Writes: true}
	if _, err := g.Run(t.Context(), repo, ref, hooks); err != nil {
		t.Fatal(err)
	}
	return id
}

// noMark fails the test when the planted program left a mark; err is the run's, named alongside.
func noMark(t *testing.T, what, mark string, err error) {
	t.Helper()
	if b, rerr := os.ReadFile(mark); rerr == nil {
		t.Errorf("%s: the repository's program ran (%q); the run gave %v", what, b, err)
	}
}

// refused fails the test unless err is ErrUnknownVerb and the planted program left no mark.
func refused(t *testing.T, what, mark string, err error) {
	t.Helper()
	noMark(t, what, mark, err)
	if !errors.Is(err, ErrUnknownVerb) {
		t.Errorf("%s: %v, want ErrUnknownVerb", what, err)
	}
}

// appendConfig adds text to the configuration of the repository at repo, its .git/config, or its
// own config when repo is a bare repository.
func appendConfig(t *testing.T, repo, text string) {
	t.Helper()
	path := filepath.Join(repo, ".git", "config")
	if _, err := os.Stat(path); err != nil {
		path = filepath.Join(repo, "config")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// writeFile writes body at path, making its folder.
func writeFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// slash is p with forward slashes, as git's configuration and sh take a path on every system.
func slash(p string) string { return filepath.ToSlash(p) }
