package gitrun

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	testenv "github.com/birdtable/go-testkit"
)

// history is a repository of a commit on gittest.Repo's first, base; left and right, each on base;
// merge, of left and right; and orphan, with no parent. t1 is base's tree.
type history struct {
	*repo
	t1, base, left, right, merge, orphan string
}

func newHistory(t *testing.T) history {
	t.Helper()
	r := newRepo(t, map[string]string{"a.txt": "a\n"})
	h := history{repo: r}
	h.t1 = r.files(map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	h.base = r.commit(h.t1, "base\n", r.head())
	h.left = r.commit(r.files(map[string]string{"a.txt": "left\n"}), "left\n", h.base)
	h.right = r.commit(r.files(map[string]string{"a.txt": "right\n"}), "right\n", h.base)
	h.merge = r.commit(h.t1, "merge\n", h.left, h.right)
	h.orphan = r.commit(h.t1, "orphan\n")
	r.ref("refs/heads/left", h.left)
	return h
}

// isNotReady is whether err is a *NotReady of reason.
func isNotReady(err error, reason Reason) bool {
	nr, ok := errors.AsType[*NotReady](err)
	return ok && nr.Reason == reason
}

// isFailed is whether err is a *Failed.
func isFailed(err error) bool {
	_, ok := errors.AsType[*Failed](err)
	return ok
}

// ranNothing fails t when a run was recorded since before, the count of runs then.
func ranNothing(t *testing.T, r *repo, what string, before int) {
	t.Helper()
	if got := r.ran.verbs()[before:]; len(got) > 0 {
		t.Errorf("%s ran %q, want nothing run", what, got)
	}
}

// TestResolveNamesTheCommit: a branch, a tag's object and a full name each resolve to their commit;
// a name that names none, and a tree's name, are a *Missing matching ErrNoRev; a rev Rev refuses is
// ErrBadRev, and nothing runs. Planted failure: the verb run without ^{commit}, so a tag answers
// its own object.
func TestResolveNamesTheCommit(t *testing.T) {
	t.Parallel()
	h := newHistory(t)
	h.ref("refs/tags/v1", h.annotated("v1", h.base, "commit"))
	ctx := t.Context()
	for rev, want := range map[string]string{"refs/heads/left": h.left, "left": h.left, "v1": h.base, h.merge: h.merge} {
		if got, err := h.g.Resolve(ctx, h.dir, rev); got != want || err != nil {
			t.Errorf("Resolve(%q): %q, %v, want %q", rev, got, err, want)
		}
	}
	for _, rev := range []string{"nope", h.t1} {
		_, err := h.g.Resolve(ctx, h.dir, rev)
		m, ok := errors.AsType[*Missing](err)
		if !ok || m.Rev != rev || !errors.Is(err, ErrNoRev) {
			t.Errorf("Resolve(%q): %v, want a *Missing naming it, matching ErrNoRev", rev, err)
		}
	}
	before := len(h.ran.verbs())
	if _, err := h.g.Resolve(ctx, h.dir, "--output=x"); !errors.Is(err, ErrBadRev) {
		t.Errorf("Resolve of an option: %v, want ErrBadRev", err)
	}
	ranNothing(t, h.repo, "Resolve of an option", before)
}

// TestBaseIsTheOneMergeBase: two commits with one merge base answer it; none in common, and two
// bases (a criss-cross), are a *NoBase counting them, matching ErrNoBase, and no base is picked.
// Planted failure: the first of two bases answered.
func TestBaseIsTheOneMergeBase(t *testing.T) {
	t.Parallel()
	h := newHistory(t)
	ctx := t.Context()
	if got, err := h.g.Base(ctx, h.dir, "left", h.right); got != h.base || err != nil {
		t.Errorf("Base(left, right): %q, %v, want %q", got, err, h.base)
	}
	x := h.commit(h.t1, "x\n", h.left, h.right)
	y := h.commit(h.t1, "y\n", h.right, h.left)
	for _, c := range []struct {
		a, b  string
		bases int
	}{{h.left, h.orphan, 0}, {x, y, 2}} {
		_, err := h.g.Base(ctx, h.dir, c.a, c.b)
		nb, ok := errors.AsType[*NoBase](err)
		if !ok || nb.Bases != c.bases || !errors.Is(err, ErrNoBase) {
			t.Errorf("Base(%s, %s): %v, want a *NoBase of %d bases", c.a, c.b, err, c.bases)
		}
	}
}

// TestAShallowCloneAnswersNoHistory: in a shallow clone Base, Commits and Messages are a
// *NotReady, Shallow, and no merge-base, rev-list or cat-file runs: on a cut history each answers
// a wrong list. Planted failure: Base's notShallow call taken out.
func TestAShallowCloneAnswersNoHistory(t *testing.T) {
	t.Parallel()
	h := newHistory(t)
	writeFile(t, h.gitDir("shallow"), h.base+"\n", 0o600)
	ctx := t.Context()
	before := len(h.ran.verbs())
	_, err := h.g.Base(ctx, h.dir, h.left, h.right)
	if !isNotReady(err, Shallow) {
		t.Errorf("Base: %v, want a *NotReady, Shallow", err)
	}
	if _, err := h.g.Commits(ctx, h.dir, h.base, h.merge); !isNotReady(err, Shallow) {
		t.Errorf("Commits: %v, want a *NotReady, Shallow", err)
	}
	if _, err := h.g.Messages(ctx, h.dir, h.base, h.merge); !isNotReady(err, Shallow) {
		t.Errorf("Messages: %v, want a *NotReady, Shallow", err)
	}
	for _, v := range h.ran.verbs()[before:] {
		if v == "merge-base" || v == "commits-between" || v == "range-commits" || v == "commit-objects" {
			t.Errorf("%s ran in a shallow clone", v)
		}
	}
}

// TestCommitsListsEachAfterItsParents: the commits of to that from lacks, each with its parents,
// every commit after its parents; none is an empty list. Planted failure: --reverse dropped.
func TestCommitsListsEachAfterItsParents(t *testing.T) {
	t.Parallel()
	h := newHistory(t)
	ctx := t.Context()
	got, err := h.g.Commits(ctx, h.dir, h.base, h.merge)
	if err != nil || len(got) != 3 {
		t.Fatalf("Commits(base, merge): %+v, %v, want three", got, err)
	}
	sides := []string{got[0].ID, got[1].ID}
	slices.Sort(sides)
	want := []string{h.left, h.right}
	slices.Sort(want)
	if !slices.Equal(sides, want) || !slices.Equal(got[0].Parents, []string{h.base}) || !slices.Equal(got[1].Parents, []string{h.base}) {
		t.Errorf("Commits(base, merge) begins %+v, want left and right, each on base", got[:2])
	}
	if got[2].ID != h.merge || !slices.Equal(got[2].Parents, []string{h.left, h.right}) {
		t.Errorf("Commits(base, merge) ends %+v, want merge on left and right", got[2])
	}
	if got, err := h.g.Commits(ctx, h.dir, h.merge, h.base); got == nil || len(got) != 0 || err != nil {
		t.Errorf("Commits(merge, base): %#v, %v, want an empty list", got, err)
	}
}

// TestMessagesReadsEachAsStored: each message of the range as its object stores it, sorted by
// commit; a header naming another encoding is ErrHidden; an end that is a short name, or a tag's
// object, is ErrBadRev, and a short name runs nothing. Planted failure: fullName taking a short
// name.
func TestMessagesReadsEachAsStored(t *testing.T) {
	t.Parallel()
	h := newHistory(t)
	ctx := t.Context()
	got, err := h.g.Messages(ctx, h.dir, h.base, h.merge)
	want := []Message{{h.left, "left\n"}, {h.right, "right\n"}, {h.merge, "merge\n"}}
	slices.SortFunc(want, func(a, b Message) int { return strings.Compare(a.Commit, b.Commit) })
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Messages(base, merge): %+v, %v, want %+v", got, err, want)
	}
	hidden := h.commitWith("encoding ISO-8859-1\n", h.t1, "caf\xe9\n", h.base)
	if _, err := h.g.Messages(ctx, h.dir, h.base, hidden); !errors.Is(err, ErrHidden) {
		t.Errorf("Messages of a Latin-1 commit: %v, want ErrHidden", err)
	}
	before := len(h.ran.verbs())
	if _, err := h.g.Messages(ctx, h.dir, h.base[:12], h.merge); !errors.Is(err, ErrBadRev) {
		t.Errorf("Messages from a short name: %v, want ErrBadRev", err)
	}
	ranNothing(t, h.repo, "Messages from a short name", before)
	tag := h.annotated("v1", h.merge, "commit")
	if _, err := h.g.Messages(ctx, h.dir, h.base, tag); !errors.Is(err, ErrBadRev) {
		t.Errorf("Messages to a tag's object: %v, want ErrBadRev", err)
	}
	if got, err := h.g.Messages(ctx, h.dir, h.merge, h.base); got == nil || len(got) != 0 || err != nil {
		t.Errorf("Messages(merge, base): %#v, %v, want an empty list", got, err)
	}
}

// TestEntriesListTheTreeAndTheIndex: Entries lists a commit's files, links and submodules, sorted;
// Files the same but the submodules; "" lists the index; an empty tree is an empty list. A root
// below the top is a *NotReady, BelowTop; an index holding a path at more than one stage a
// *NotReady, MergeInProgress; a rev that names no commit a *Missing. Planted failure: Files
// keeping the submodules.
func TestEntriesListTheTreeAndTheIndex(t *testing.T) {
	t.Parallel()
	h := newHistory(t)
	ctx := t.Context()
	c := h.commit(h.tree(map[string]entry{"z.txt": file("zz\n"), "l": link("z.txt"), "sub": submodule(h.base), "bin/run": {"100755", "#!\n"}}), "c\n")
	got, err := h.g.Entries(ctx, h.dir, c)
	if err != nil || len(got) != 4 {
		t.Fatalf("Entries: %+v, %v, want four", got, err)
	}
	paths := []string{got[0].Path, got[1].Path, got[2].Path, got[3].Path}
	if !slices.Equal(paths, []string{"bin/run", "l", "sub", "z.txt"}) || !got[0].Exec || !got[1].Link || got[1].Size != 5 ||
		!got[2].Submodule || got[2].Object != h.base || got[3].Size != 3 {
		t.Errorf("Entries: %+v", got)
	}
	files, err := h.g.Files(ctx, h.dir, c)
	if err != nil || len(files) != 3 || slices.ContainsFunc(files, func(e Entry) bool { return e.Submodule }) {
		t.Errorf("Files: %+v, %v, want the entries but the submodule", files, err)
	}
	empty := h.commit(h.tree(nil), "empty\n")
	if got, err := h.g.Files(ctx, h.dir, empty); got == nil || len(got) != 0 || err != nil {
		t.Errorf("Files of an empty tree: %#v, %v, want an empty list", got, err)
	}
	if got, err := h.g.Files(ctx, h.dir, ""); err != nil || len(got) != 1 || got[0].Path != "a.txt" {
		t.Errorf("Files of the index: %+v, %v, want a.txt", got, err)
	}
	if _, err := h.g.Files(ctx, h.dir, "nope"); !errors.Is(err, ErrNoRev) {
		t.Errorf("Files of nope: %v, want ErrNoRev", err)
	}
	below := filepath.Join(h.dir, "below")
	if err := os.Mkdir(below, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, rev := range []string{"", c} {
		if _, err := h.g.Files(ctx, below, rev); !isNotReady(err, BelowTop) {
			t.Errorf("Files(%q) below the top: %v, want a *NotReady, BelowTop", rev, err)
		}
	}
	ours, theirs := h.blob("ours\n"), h.blob("theirs\n")
	h.git(fmt.Sprintf("100644 %s 2\tc.txt\n100644 %s 3\tc.txt\n", ours, theirs), "", "update-index", "--index-info")
	if _, err := h.g.Files(ctx, h.dir, ""); !isNotReady(err, MergeInProgress) {
		t.Errorf("Files of an unmerged index: %v, want a *NotReady, MergeInProgress", err)
	}
}

// TestBlobReadsAFileByTheListing: Blob answers a file's content, an empty one as an empty slice;
// a link, a submodule and a path the listing lacks are fs.ErrNotExist; a path checkTreePath refuses
// is ErrBadPath and nothing runs. Blobs answers each in the order given, none as an empty list, and
// one Blob would refuse as the error. Planted failure: pick taking a link.
func TestBlobReadsAFileByTheListing(t *testing.T) {
	t.Parallel()
	h := newHistory(t)
	ctx := t.Context()
	c := h.commit(h.tree(map[string]entry{"a.txt": file("hello\n"), "empty": file(""), "l": link("a.txt"), "sub": submodule(h.base)}), "c\n")
	if got, err := h.g.Blob(ctx, h.dir, c, "a.txt"); string(got) != "hello\n" || err != nil {
		t.Errorf("Blob(a.txt): %q, %v", got, err)
	}
	if got, err := h.g.Blob(ctx, h.dir, c, "empty"); got == nil || len(got) != 0 || err != nil {
		t.Errorf("Blob(empty): %#v, %v, want an empty slice", got, err)
	}
	if got, err := h.g.Blob(ctx, h.dir, "", "a.txt"); string(got) != "a\n" || err != nil {
		t.Errorf("Blob of the index: %q, %v", got, err)
	}
	for _, p := range []string{"l", "sub", "nope"} {
		if _, err := h.g.Blob(ctx, h.dir, c, p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Blob(%s): %v, want fs.ErrNotExist", p, err)
		}
	}
	before := len(h.ran.verbs())
	if _, err := h.g.Blob(ctx, h.dir, c, "../x"); !errors.Is(err, ErrBadPath) {
		t.Errorf("Blob(../x): %v, want ErrBadPath", err)
	}
	ranNothing(t, h.repo, "Blob(../x)", before)
	got, err := h.g.Blobs(ctx, h.dir, c, []string{"empty", "a.txt", "empty", "a.txt"})
	if err != nil || len(got) != 4 || string(got[0]) != "" || string(got[1]) != "hello\n" || string(got[3]) != "hello\n" {
		t.Errorf("Blobs: %q, %v", got, err)
	}
	if got, err := h.g.Blobs(ctx, h.dir, c, nil); got == nil || len(got) != 0 || err != nil {
		t.Errorf("Blobs of none: %#v, %v, want an empty list", got, err)
	}
	if got, err := h.g.Blobs(ctx, h.dir, c, []string{"a.txt", "l"}); got != nil || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Blobs with a link: %q, %v, want fs.ErrNotExist and no content", got, err)
	}
}

// TestTagsPeelEachToItsCommit: a lightweight tag, an annotated one and a tag of a tag each answer
// their commit, sorted by name; none is an empty list; a tag of a tree is a *Failed. Planted
// failure: a tag of a tag answered as its first object.
func TestTagsPeelEachToItsCommit(t *testing.T) {
	t.Parallel()
	h := newHistory(t)
	ctx := t.Context()
	if got, err := h.g.Tags(ctx, h.dir); got == nil || len(got) != 0 || err != nil {
		t.Errorf("Tags of none: %#v, %v, want an empty list", got, err)
	}
	v2 := h.annotated("v2", h.base, "commit")
	h.ref("refs/tags/v1", h.left)
	h.ref("refs/tags/v2", v2)
	h.ref("refs/tags/v3", h.annotated("v3", v2, "tag"))
	want := []Tag{{"v1", h.left}, {"v2", h.base}, {"v3", h.base}}
	if got, err := h.g.Tags(ctx, h.dir); !slices.Equal(got, want) || err != nil {
		t.Errorf("Tags: %+v, %v, want %+v", got, err, want)
	}
	h.ref("refs/tags/t", h.t1)
	if _, err := h.g.Tags(ctx, h.dir); !isFailed(err) {
		t.Errorf("Tags with a tag of a tree: %v, want a *Failed", err)
	}
}

// TestWhoReadsTheIdentity: no identity, and half of one, are a *NotReady, NoIdentity, naming what is
// missing; both halves answer them. config runs without Writes only as gitrun's own verb word for
// word, so the same words with one more are refused. Planted failure: verbWho taken off ownConfig.
func TestWhoReadsTheIdentity(t *testing.T) {
	t.Parallel()
	r := newRepo(t, map[string]string{"a.txt": "a\n"})
	ctx := t.Context()
	if _, err := r.g.Who(ctx, r.dir); !isNotReady(err, NoIdentity) {
		t.Errorf("Who with none: %v, want a *NotReady, NoIdentity", err)
	}
	appendConfig(t, r.dir, "[user]\n\tname = A U Thor\n")
	_, err := r.g.Who(ctx, r.dir)
	if nr, ok := errors.AsType[*NotReady](err); !ok || nr.Reason != NoIdentity || nr.Missing != "user.email" {
		t.Errorf("Who with a name alone: %v, want a *NotReady naming user.email", err)
	}
	appendConfig(t, r.dir, "[user]\n\temail = author@example.com\n")
	if got, err := r.g.Who(ctx, r.dir); got != (Identity{"A U Thor", "author@example.com"}) || err != nil {
		t.Errorf("Who: %+v, %v", got, err)
	}
	more := verbWho()
	more.Args = append(more.Args, Word("x"))
	if _, err := r.g.Run(ctx, r.dir, more, Input{}); !errors.Is(err, ErrUnknownVerb) {
		t.Errorf("config with one word more than gitrun's own: %v, want ErrUnknownVerb", err)
	}
}

// TestMergingReadsTheMergeHeadFile: no MERGE_HEAD file is an empty list, though a tag named
// MERGE_HEAD resolves; the file's commits are answered in its order; a file naming a tree or a
// tag's object, holding what git does not write, a link at its name, or past the cap, is a
// *Failed. Planted failure: MERGE_HEAD read as a rev, so the tag answers.
func TestMergingReadsTheMergeHeadFile(t *testing.T) {
	t.Parallel()
	h := newHistory(t)
	ctx := t.Context()
	h.ref("refs/tags/MERGE_HEAD", h.base)
	if got, err := h.g.Merging(ctx, h.dir); got == nil || len(got) != 0 || err != nil {
		t.Errorf("Merging with no file: %#v, %v, want an empty list", got, err)
	}
	mergeHead := h.gitDir("MERGE_HEAD")
	writeFile(t, mergeHead, h.right+"\n"+h.left+"\n", 0o600)
	if got, err := h.g.Merging(ctx, h.dir); !slices.Equal(got, []string{h.right, h.left}) || err != nil {
		t.Errorf("Merging: %q, %v, want right and left", got, err)
	}
	for name, text := range map[string]string{
		"a tree":            h.t1 + "\n",
		"a tag's object":    h.annotated("v1", h.left, "commit") + "\n",
		"no ending newline": h.left,
		"no name":           "",
		"words":             "not a name\n",
		"past the cap":      strings.Repeat(h.left+"\n", maxMergeHead/len(h.left)+1),
	} {
		writeFile(t, mergeHead, text, 0o600)
		if _, err := h.g.Merging(ctx, h.dir); !isFailed(err) {
			t.Errorf("Merging of %s: %v, want a *Failed", name, err)
		}
	}
	elsewhere := filepath.Join(t.TempDir(), "MERGE_HEAD")
	writeFile(t, elsewhere, h.left+"\n", 0o600)
	if err := os.Remove(mergeHead); err != nil {
		t.Fatal(err)
	}
	testenv.Link(t, elsewhere, mergeHead)
	if got, err := h.g.Merging(ctx, h.dir); !isFailed(err) {
		t.Errorf("Merging through a link: %q, %v, want a *Failed", got, err)
	}
}

// TestWorkObjectsHashesTheWorkTreeAsItIs: a regular file answers the name of its bytes; one absent,
// a folder, a link, a file below a link, a name --stdin-paths would unquote and a path checkTreePath
// refuses each answer "". No attribute is read, so a clean filter the repository names never runs,
// and nothing is written. No path runs nothing. Planted failure: --no-filters dropped.
func TestWorkObjectsHashesTheWorkTreeAsItIs(t *testing.T) {
	t.Parallel()
	r := newRepo(t, map[string]string{"a.txt": "a\n"})
	_, prog, mark := planted(t)
	appendConfig(t, r.dir, fmt.Sprintf("[filter \"x\"]\n\tclean = %s\n", slash(prog)))
	r.write(".gitattributes", "* filter=x text eol=crlf\n")
	r.write("a.txt", "work\nonly\n")
	r.write("d/b.txt", "b\n")
	// Windows takes no " in a name; there the path is absent, and answers "" as well
	_ = os.WriteFile(filepath.Join(r.dir, `"q`), []byte("q\n"), 0o600)
	if err := os.Mkdir(filepath.Join(r.dir, "dir"), 0o750); err != nil {
		t.Fatal(err)
	}
	testenv.Link(t, "a.txt", filepath.Join(r.dir, "l"))
	testenv.Link(t, "d", filepath.Join(r.dir, "ld"))
	ctx := t.Context()
	paths := []string{"a.txt", "nope", "dir", "l", "ld/b.txt", "d/b.txt", `"q`, "../a.txt"}
	got, err := r.g.WorkObjects(ctx, r.dir, paths)
	noMark(t, "WorkObjects", mark, err)
	if err != nil || len(got) != len(paths) {
		t.Fatalf("WorkObjects: %q, %v", got, err)
	}
	ask := Verb{Name: "cat-file", Args: []Arg{Word("cat-file"), Word("-e"), Slot(OID())}, Max: maxStdout, Objects: true}
	if _, err := r.g.Run(ctx, r.dir, ask, Input{}, value(t, OID(), got[0])); err == nil {
		t.Errorf("WorkObjects wrote %s", got[0])
	}
	want := []string{r.blob("work\nonly\n"), "", "", "", "", r.blob("b\n"), "", ""}
	if !slices.Equal(got, want) {
		t.Errorf("WorkObjects:\n%q\nwant\n%q", got, want)
	}
	before := len(r.ran.verbs())
	if got, err := r.g.WorkObjects(ctx, r.dir, []string{"nope", "dir"}); !slices.Equal(got, []string{"", ""}) || err != nil {
		t.Errorf("WorkObjects of no file: %q, %v", got, err)
	}
	if got, err := r.g.WorkObjects(ctx, r.dir, nil); got == nil || len(got) != 0 || err != nil {
		t.Errorf("WorkObjects of none: %#v, %v, want an empty list", got, err)
	}
	ranNothing(t, r, "WorkObjects of no file", before)
}

// TestBareIsTheCallerSayingSo: Bare false on a folder holding a bare repository's files reads no
// config from it, as safe.bareRepository=explicit has it; Bare, the caller saying the folder is a
// bare repository, reads it as one. Planted failure: env adding no GIT_DIR for a Bare verb.
func TestBareIsTheCallerSayingSo(t *testing.T) {
	t.Parallel()
	r := newRepo(t, map[string]string{"a.txt": "a\n"})
	ctx := t.Context()
	bare := filepath.Join(t.TempDir(), "cache")
	if err := os.Mkdir(bare, 0o750); err != nil {
		t.Fatal(err)
	}
	initBare := Verb{Name: "init", Args: []Arg{Word("init"), Word("-q"), Word("--bare"), Slot(Path())}, Max: maxStdout, Writes: true}
	if _, err := r.g.Run(ctx, r.dir, initBare, Input{Hooks: r.hooks}, value(t, Path(), bare)); err != nil {
		t.Fatalf("init --bare: %v", err)
	}
	appendConfig(t, bare, "[user]\n\tname = cached\n")
	isBare := Verb{Name: "rev-parse", Args: words("rev-parse", "--is-bare-repository"), Max: maxStdout}
	name := Verb{Name: "config", Args: words("config", "--get", "user.name"), Max: maxStdout, Writes: true}
	for _, c := range []struct {
		v  Verb
		in Input
	}{{isBare, Input{}}, {name, Input{Hooks: r.hooks}}} {
		out, err := r.g.Run(ctx, bare, c.v, c.in)
		if _, ok := errors.AsType[*Exited](err); !ok {
			t.Errorf("%s with Bare false: %q, %v, want an *Exited", c.v.Name, out, err)
		}
		c.v.Bare = true
		out, err = r.g.Run(ctx, bare, c.v, c.in)
		if want := map[string]string{"rev-parse": "true\n", "config": "cached\n"}[c.v.Name]; string(out) != want || err != nil {
			t.Errorf("%s with Bare: %q, %v, want %q", c.v.Name, out, err, want)
		}
	}
}

// TestTheReadsRunFromManyGoroutines: one Git answers the read methods from many goroutines at once,
// each the answer it gives alone, and under -race no access to its band or its tree cache races.
// Planted failure: the cache's lock taken out.
func TestTheReadsRunFromManyGoroutines(t *testing.T) {
	t.Parallel()
	h := newHistory(t)
	ctx := t.Context()
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			rev := []string{h.left, h.right, h.merge, h.base}[i%4]
			if got, err := h.g.Resolve(ctx, h.dir, rev); got != rev || err != nil {
				t.Errorf("Resolve(%s): %q, %v", rev, got, err)
			}
			if files, err := h.g.Files(ctx, h.dir, rev); err != nil || len(files) == 0 {
				t.Errorf("Files(%s): %+v, %v", rev, files, err)
			}
			if got, err := h.g.Blob(ctx, h.dir, h.merge, "b.txt"); string(got) != "b\n" || err != nil {
				t.Errorf("Blob: %q, %v", got, err)
			}
			if got, err := h.g.Base(ctx, h.dir, h.left, h.right); got != h.base || err != nil {
				t.Errorf("Base: %q, %v", got, err)
			}
		})
	}
	wg.Wait()
}

// TestTheTreeCacheHoldsAtMostItsCap: a Git keeps the listings of the last maxTrees commits it read
// and no more: the commit read first, once maxTrees others are read after it, is listed again by
// ls-tree, and the last read is not. Planted failure: put with no eviction.
func TestTheTreeCacheHoldsAtMostItsCap(t *testing.T) {
	t.Parallel()
	r := newRepo(t, map[string]string{"a.txt": "a\n"})
	ctx := t.Context()
	commits := make([]string, maxTrees+1)
	for i := range commits {
		commits[i] = r.commit(r.files(map[string]string{"n": fmt.Sprintln(i)}), fmt.Sprintln(i))
		if _, err := r.g.Files(ctx, r.dir, commits[i]); err != nil {
			t.Fatal(err)
		}
	}
	listed := func(rev string) int {
		t.Helper()
		before := len(r.ran.verbs())
		if _, err := r.g.Files(ctx, r.dir, rev); err != nil {
			t.Fatal(err)
		}
		return strings.Count(strings.Join(r.ran.verbs()[before:], " "), "tree-files")
	}
	if n := listed(commits[maxTrees]); n != 0 {
		t.Errorf("the last commit read was listed again (%d), want it held", n)
	}
	if n := listed(commits[0]); n != 1 {
		t.Errorf("the first commit read was listed %d times, want once, as the cache holds %d", n, maxTrees)
	}
}

// TestAReadOnAGitTooOldRunsNothingElse: on a git before 2.38 each read method that reads objects
// is a *NotReady, TooOld, and only version runs, once, as the band is kept. Planted failure: Resolve opening with no Ready.
func TestAReadOnAGitTooOldRunsNothingElse(t *testing.T) {
	t.Parallel()
	ran := &runs{}
	g := newGit(t, versioned(t, "git version 2.37.9\n"), ran)
	root := t.TempDir()
	ctx := t.Context()
	for name, call := range map[string]func() error{
		"Resolve": func() error { _, err := g.Resolve(ctx, root, "HEAD"); return err },
		"Files":   func() error { _, err := g.Files(ctx, root, ""); return err },
		"Tags":    func() error { _, err := g.Tags(ctx, root); return err },
		"Merging": func() error { _, err := g.Merging(ctx, root); return err },
	} {
		before := len(ran.verbs())
		if err := call(); !isNotReady(err, TooOld) {
			t.Errorf("%s: %v, want a *NotReady, TooOld", name, err)
		}
		if got := ran.verbs()[before:]; slices.ContainsFunc(got, func(v string) bool { return v != "version" }) {
			t.Errorf("%s ran %q, want version alone, or nothing once the version is known", name, got)
		}
	}
}
