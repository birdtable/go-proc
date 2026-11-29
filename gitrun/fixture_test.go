package gitrun

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/birdtable/go-proc/gitenv/gittest"
)

// repo is a repository the read API's tests build with gitrun's own runs, plumbing alone: blobs,
// trees through an index of the test's own, and commits and tags written whole as objects with a
// fixed author and date. No program is started but through Run, so the build is held to the rules
// the reads are.
type repo struct {
	t     *testing.T
	g     *Git
	ran   *runs
	dir   string
	hooks Value
}

// newRepo is gittest.Repo of files, with a Git of the host's git to build on it and read it, whose runs ran records.
func newRepo(t *testing.T, files map[string]string) *repo {
	t.Helper()
	ran := &runs{}
	return &repo{t: t, g: newGit(t, gittest.GitPath(t), ran), ran: ran, dir: gittest.Repo(t, files, nil), hooks: value(t, Path(), t.TempDir())}
}

// git runs args in the repository, with stdin on a verb that reads it and index as its index when that
// is not "", and is what it printed, trimmed. A subcommand off the read list runs with Writes.
func (r *repo) git(stdin, index string, args ...string) string {
	r.t.Helper()
	v := Verb{Name: args[0], Args: words(args...), Max: maxListing, Writes: !slices.Contains(reads(), args[0])}
	var in Input
	if v.Writes {
		in.Hooks = r.hooks
	}
	if slices.Contains(args, "--stdin") || slices.Contains(args, "--index-info") {
		v.Stdin, in.Stdin = true, []byte(stdin)
	}
	if index != "" {
		v.Index, in.Index = true, value(r.t, Path(), index)
	}
	out, err := r.g.Run(r.t.Context(), r.dir, v, in)
	if err != nil {
		r.t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out))
}

// object writes text as an object of kind and is its name.
func (r *repo) object(kind, text string) string {
	r.t.Helper()
	return r.git(text, "", "hash-object", "-t", kind, "-w", "--stdin")
}

// blob writes text as a blob and is its name.
func (r *repo) blob(text string) string {
	r.t.Helper()
	return r.object("blob", text)
}

// entry is one path of a tree the fixture writes: a file's text, a link's target, or a submodule's
// commit.
type entry struct {
	mode, text string
}

func file(text string) entry     { return entry{"100644", text} }
func link(target string) entry   { return entry{"120000", target} }
func submodule(oid string) entry { return entry{"160000", oid} }

// tree writes a tree of entries, through an index of its own, and is its name.
func (r *repo) tree(entries map[string]entry) string {
	r.t.Helper()
	index := filepath.Join(r.t.TempDir(), "index")
	paths := make([]string, 0, len(entries))
	for p := range entries {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var info strings.Builder
	for _, p := range paths {
		e := entries[p]
		oid := e.text
		if e.mode != "160000" {
			oid = r.blob(e.text)
		}
		fmt.Fprintf(&info, "%s %s\t%s\n", e.mode, oid, p)
	}
	if info.Len() > 0 {
		r.git(info.String(), index, "update-index", "--add", "--index-info")
	}
	return r.git("", index, "write-tree")
}

// files is tree of regular files alone.
func (r *repo) files(texts map[string]string) string {
	r.t.Helper()
	entries := map[string]entry{}
	for p, s := range texts {
		entries[p] = file(s)
	}
	return r.tree(entries)
}

// stamp is the author and committer line of every commit the fixture writes.
const stamp = "A U Thor <author@example.com> 1700000000 +0000"

// commit writes a commit of tree with message and parents, and is its name.
func (r *repo) commit(tree, message string, parents ...string) string {
	r.t.Helper()
	return r.commitWith("", tree, message, parents...)
}

// commitWith is commit with header lines after the committer.
func (r *repo) commitWith(header, tree, message string, parents ...string) string {
	r.t.Helper()
	var b strings.Builder
	b.WriteString("tree " + tree + "\n")
	for _, p := range parents {
		b.WriteString("parent " + p + "\n")
	}
	b.WriteString("author " + stamp + "\ncommitter " + stamp + "\n" + header + "\n" + message)
	return r.object("commit", b.String())
}

// ref points name at oid.
func (r *repo) ref(name, oid string) {
	r.t.Helper()
	r.git("", "", "update-ref", name, oid)
}

// annotated writes a tag object named name of the object oid of kind, and is its name.
func (r *repo) annotated(name, oid, kind string) string {
	r.t.Helper()
	return r.object("tag", fmt.Sprintf("object %s\ntype %s\ntag %s\ntagger %s\n\n%s\n", oid, kind, name, stamp, name))
}

// head is the commit HEAD names.
func (r *repo) head() string {
	r.t.Helper()
	return r.git("", "", "rev-parse", "HEAD")
}

// gitDir is the path of a file of the repository's git folder.
func (r *repo) gitDir(name string) string {
	return filepath.Join(r.dir, ".git", filepath.FromSlash(name))
}

// write writes text to the file name of the work tree, slash-separated, making its folders.
func (r *repo) write(name, text string) {
	r.t.Helper()
	p := filepath.Join(r.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		r.t.Fatal(err)
	}
	writeFile(r.t, p, text, 0o600)
}
