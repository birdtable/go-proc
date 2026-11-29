package gitrun

import (
	"errors"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// A commit's object name, a blob's, and a SHA-256 name, for the cases and the seeds.
const (
	seedCommit = "0123456789abcdef0123456789abcdef01234567"
	seedBlob   = "89abcdef0123456789abcdef0123456789abcdef"
	seed256    = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

// oids is each text as a Value of OID.
func oids(t *testing.T, ss ...string) []Value {
	t.Helper()
	out := make([]Value, 0, len(ss))
	for _, s := range ss {
		out = append(out, value(t, OID(), s))
	}
	return out
}

// TestEachReaderReadsWhatGitPrints: each reader's answer for output as git prints it, field for
// field: a tree's files, links and submodules in git's order; the index's stage-0 entries and
// whether a path is at another stage; tags of a commit and of a tag; merge bases, a range, one
// object name; commits' messages as stored; blobs, an empty one as an empty slice; SHA-256 names
// as SHA-1 names.
//
// What it costs when this fails: a read API that answers a file with the wrong mode, size or
// object, a tag at the tag object and not its commit, or a message re-coded or cut.
func TestEachReaderReadsWhatGitPrints(t *testing.T) {
	t.Parallel()
	tree, err := parseTree([]byte("100644 blob " + seedBlob + "       2\ta\x00" +
		"100755 blob " + seedBlob + "      10\td/run.sh\x00" +
		"120000 blob " + seedBlob + "       1\tl\x00" +
		"160000 commit " + seedCommit + "       -\tsub\x00"))
	wantTree := []Entry{
		{Path: "a", Object: seedBlob, Size: 2},
		{Path: "d/run.sh", Object: seedBlob, Size: 10, Exec: true},
		{Path: "l", Object: seedBlob, Size: 1, Link: true},
		{Path: "sub", Object: seedCommit, Submodule: true},
	}
	if err != nil || !reflect.DeepEqual(tree, wantTree) {
		t.Errorf("parseTree: %+v, %v; want %+v", tree, err, wantTree)
	}
	if tree, err := parseTree([]byte("100644 blob " + seed256 + " 2\ta\x00")); err != nil || len(tree) != 1 || tree[0].Object != seed256 {
		t.Errorf("parseTree of a SHA-256 tree: %+v, %v", tree, err)
	}
	if tree, err := parseTree(nil); err != nil || tree != nil {
		t.Errorf("parseTree of an empty tree: %+v, %v; want none", tree, err)
	}

	index, unmerged, err := parseIndex([]byte("100644 " + seedBlob + " 2 0\ta\x00" +
		"100755 " + seedBlob + " 0 0\tb/c\x00" +
		"120000 " + seedBlob + " 1 0\tl\x00" +
		"160000 " + seedCommit + " - 0\tsub\x00"))
	wantIndex := []Entry{
		{Path: "a", Object: seedBlob, Size: 2},
		{Path: "b/c", Object: seedBlob, Exec: true},
		{Path: "l", Object: seedBlob, Size: 1, Link: true},
		{Path: "sub", Object: seedCommit, Submodule: true},
	}
	if err != nil || unmerged || !reflect.DeepEqual(index, wantIndex) {
		t.Errorf("parseIndex: %+v, %v, %v; want %+v, not unmerged", index, unmerged, err, wantIndex)
	}
	index, unmerged, err = parseIndex([]byte("100644 " + seedBlob + " 2 0\tz\x00" +
		"100644 " + seedBlob + " 2 1\ta\x00100644 " + seedBlob + " 2 2\ta\x00100644 " + seedBlob + " 2 3\ta\x00"))
	if err != nil || !unmerged || len(index) != 1 || index[0].Path != "z" {
		t.Errorf("parseIndex of a merge in progress: %+v, %v, %v; want z alone and unmerged", index, unmerged, err)
	}

	tags, err := parseTags([]byte("refs/tags/v1\x00commit\x00" + seedCommit + "\x00\x00\n" +
		"refs/tags/release/v2\x00tag\x00" + seedBlob + "\x00commit\x00" + seedCommit + "\n"))
	wantTags := []Tag{{Name: "v1", Commit: seedCommit}, {Name: "release/v2", Commit: seedCommit}}
	if err != nil || !reflect.DeepEqual(tags, wantTags) {
		t.Errorf("parseTags: %+v, %v; want %+v", tags, err, wantTags)
	}

	bases, err := parseBases([]byte(seedCommit + "\n" + seedBlob + "\n"))
	if err != nil || !reflect.DeepEqual(bases, oids(t, seedCommit, seedBlob)) {
		t.Errorf("parseBases: %+v, %v", bases, err)
	}
	if bases, err := parseBases(nil); err != nil || bases != nil {
		t.Errorf("parseBases of none: %+v, %v; want none", bases, err)
	}
	rng, err := parseRange([]byte(seedCommit+"\n"+seedBlob+"\n"), 40)
	if err != nil || !reflect.DeepEqual(rng, oids(t, seedCommit, seedBlob)) {
		t.Errorf("parseRange: %+v, %v", rng, err)
	}
	if one, err := parseOIDLine([]byte(seed256 + "\n")); err != nil || one != value(t, OID(), seed256) {
		t.Errorf("parseOIDLine: %+v, %v", one, err)
	}
	readsCatFile(t)
}

// readsCatFile fails t unless the readers of cat-file --batch answer commits' messages as stored
// and blobs' bytes, an empty one as an empty, non-nil slice.
func readsCatFile(t *testing.T) {
	t.Helper()
	commit := func(msg string) string {
		obj := "tree " + seedBlob + "\nauthor A <a@example.com> 1 +0000\nencoding UTF-8\n\n" + msg
		return strconv.Itoa(len(obj)) + "\n" + obj + "\n"
	}
	msgs, err := parseCommits([]byte(seedCommit+" commit "+commit("first\n\nbody\n")+
		seedBlob+" commit "+commit("é\x1b[31m\n")), oids(t, seedCommit, seedBlob))
	wantMsgs := []Message{{Commit: seedCommit, Text: "first\n\nbody\n"}, {Commit: seedBlob, Text: "é\x1b[31m\n"}}
	if err != nil || !reflect.DeepEqual(msgs, wantMsgs) {
		t.Errorf("parseCommits: %+v, %v; want %+v", msgs, err, wantMsgs)
	}

	files := []Entry{{Path: "a", Object: seedBlob, Size: 2}, {Path: "e", Object: seedCommit}}
	blobs, err := parseBlobs([]byte(seedBlob+" blob 2\nhi\n"+seedCommit+" blob 0\n\n"), files)
	if err != nil || len(blobs) != 2 || string(blobs[0]) != "hi" || blobs[1] == nil || len(blobs[1]) != 0 {
		t.Errorf("parseBlobs: %q, %v; want hi and an empty, non-nil file", blobs, err)
	}
}

// TestEachReaderRefusesOutputGitDoesNotPrint: each reader refuses, naming why, output git does not
// print: a record not ended as its listing ends one, a field of the wrong form or count, a mode
// that is no file's or a type that is not its mode's, an object name that is no name or of another
// length than the listing's, a path a tree may not hold, a size with a sign, a leading zero or a
// value the bytes do not carry, a path listed twice or out of git's order, a tag of no commit, a
// commit or blob headed by another object, bytes left over; and a commit whose message names an
// encoding other than UTF-8 or holds a NUL is ErrHidden. No refusal answers a value beside it.
//
// What it costs when this fails: a tree from a pull request that names a path ../x or .git/config,
// lists a link after the file below it, or a blob of a size other than it holds, read as if git
// had printed it, and a message read as less than its commit holds.
func TestEachReaderRefusesOutputGitDoesNotPrint(t *testing.T) {
	t.Parallel()
	tree := func(out string) func() (any, error) {
		return func() (any, error) { v, err := parseTree([]byte(out)); return v, err }
	}
	index := func(out string) func() (any, error) {
		return func() (any, error) {
			v, unmerged, err := parseIndex([]byte(out))
			if unmerged {
				return true, err
			}
			return v, err
		}
	}
	tags := func(out string) func() (any, error) {
		return func() (any, error) { v, err := parseTags([]byte(out)); return v, err }
	}
	bases := func(out string) func() (any, error) {
		return func() (any, error) { v, err := parseBases([]byte(out)); return v, err }
	}
	rng := func(out string) func() (any, error) {
		return func() (any, error) { v, err := parseRange([]byte(out), 40); return v, err }
	}
	line := func(out string) func() (any, error) {
		return func() (any, error) {
			v, err := parseOIDLine([]byte(out))
			if v != (Value{}) {
				return v, err
			}
			return nil, err
		}
	}
	commits := func(out string) func() (any, error) {
		return func() (any, error) {
			v, err := parseCommits([]byte(out), oids(t, seedCommit))
			return v, err
		}
	}
	blobs := func(out string) func() (any, error) {
		return func() (any, error) {
			v, err := parseBlobs([]byte(out), []Entry{{Path: "a", Object: seedBlob, Size: 2}})
			return v, err
		}
	}
	file := func(mode, typ, oid, size, path string) string {
		return mode + " " + typ + " " + oid + " " + size + "\t" + path + "\x00"
	}
	ok := file("100644", "blob", seedBlob, "2", "a")
	cases := []struct {
		name string
		run  func() (any, error)
		want string
	}{
		{"a tree record not ended by NUL", tree(strings.TrimSuffix(ok, "\x00")), "not ended by NUL"},
		{"a tree record with no tab", tree("100644 blob " + seedBlob + " 2 a\x00"), "no record of a tree"},
		{"a tree record of three fields", tree("100644 blob " + seedBlob + "\ta\x00"), "no record of a tree"},
		{"a tree's subtree", tree(file("040000", "tree", seedBlob, "-", "d")), "no file of a tree"},
		{"a file's mode with a commit's type", tree(file("100644", "commit", seedBlob, "2", "a")), "no file of a tree"},
		{"a submodule's mode with a blob's type", tree(file("160000", "blob", seedCommit, "-", "s")), "no file of a tree"},
		{"a mode git gives no file", tree(file("100600", "blob", seedBlob, "2", "a")), "no file of a tree"},
		{"an object name in upper case", tree(file("100644", "blob", strings.ToUpper(seedBlob), "2", "a")), "no object name"},
		{"an object name of 39 digits", tree(file("100644", "blob", seedBlob[1:], "2", "a")), "no object name"},
		{"object names of two lengths", tree(ok + file("100644", "blob", seed256, "2", "b")), "two lengths"},
		{"a path ../x", tree(file("100644", "blob", seedBlob, "2", "../x")), "has the part"},
		{"a path .GIT/config", tree(file("100644", "blob", seedBlob, "2", ".GIT/config")), "has the part"},
		{"a path a//b", tree(file("100644", "blob", seedBlob, "2", "a//b")), "has the part"},
		{"a path ./a", tree(file("100644", "blob", seedBlob, "2", "./a")), "has the part"},
		{"a path ending in /", tree(file("100644", "blob", seedBlob, "2", "a/")), "has the part"},
		{"a path with an escape", tree(file("100644", "blob", seedBlob, "2", "a\x1b[31m")), "control character"},
		{"a path with a newline", tree(file("100644", "blob", seedBlob, "2", "a\nb")), "control character"},
		{"a path with a backslash", tree(file("100644", "blob", seedBlob, "2", `a\b`)), "backslash"},
		{"a path not UTF-8", tree(file("100644", "blob", seedBlob, "2", "\xff")), "no path of a tree"},
		{"a path of 4097 bytes", tree(file("100644", "blob", seedBlob, "2", strings.Repeat("a", 4097))), "no path of a tree"},
		{"a size of -1", tree(file("100644", "blob", seedBlob, "-1", "a")), "no size"},
		{"a size of +2", tree(file("100644", "blob", seedBlob, "+2", "a")), "no size"},
		{"a size of 02", tree(file("100644", "blob", seedBlob, "02", "a")), "no size"},
		{"a file's size of -", tree(file("100644", "blob", seedBlob, "-", "a")), "no size"},
		{"a size of 19 digits", tree(file("100644", "blob", seedBlob, strings.Repeat("9", 19), "a")), "no size"},
		{"a submodule with a size", tree(file("160000", "commit", seedCommit, "0", "s")), "has a size"},
		{"a path listed twice", tree(ok + ok), "out of git's order"},
		{"a path out of git's order", tree(file("100644", "blob", seedBlob, "2", "zz") + file("120000", "blob", seedBlob, "1", "ld")), "out of git's order"},

		{"an index record not ended by NUL", index("100644 " + seedBlob + " 2 0\ta"), "not ended by NUL"},
		{"an index record of three fields", index("100644 " + seedBlob + " 2\ta\x00"), "no record of the index"},
		{"an index record with no tab", index("100644 " + seedBlob + " 2 0 a\x00"), "no record of the index"},
		{"an index stage of 4", index("100644 " + seedBlob + " 2 4\ta\x00"), "no record of the index"},
		{"an index stage of 00", index("100644 " + seedBlob + " 2 00\ta\x00"), "no record of the index"},
		{"an index mode git gives no file", index("040000 " + seedBlob + " 2 0\ta\x00"), "no mode of a file"},
		{"an index path listed twice", index("100644 " + seedBlob + " 2 0\ta\x00100644 " + seedBlob + " 2 0\ta\x00"), "twice"},
		{"an index path /abs", index("100644 " + seedBlob + " 2 0\t/abs\x00"), "has the part"},
		{"an unmerged index path ../x", index("100644 " + seedBlob + " 2 1\t../x\x00"), "has the part"},
		{"an index blob with no size", index("100644 " + seedBlob + " - 0\ta\x00"), "no size"},

		{"a tag line not ended by a newline", tags("refs/tags/v1\x00commit\x00" + seedCommit + "\x00\x00"), "not ended by a newline"},
		{"a tag line of three fields", tags("refs/tags/v1\x00commit\x00" + seedCommit + "\n"), "no line of the tags"},
		{"a branch among the tags", tags("refs/heads/main\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag of no name", tags("refs/tags/\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag whose name holds an escape", tags("refs/tags/a\x1bb\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag whose name has a part ..", tags("refs/tags/a/../b\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag named -x", tags("refs/tags/-x\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag named @", tags("refs/tags/@\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag named a b", tags("refs/tags/a b\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag named a^", tags("refs/tags/a^\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag named a:b", tags("refs/tags/a:b\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag named a.lock", tags("refs/tags/a.lock\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag named a@{b", tags("refs/tags/a@{b\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag named x/.hidden", tags("refs/tags/x/.hidden\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag named a~1", tags("refs/tags/a~1\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag whose name holds U+202E", tags("refs/tags/a\u202eb\x00commit\x00" + seedCommit + "\x00\x00\n"), "no tag's ref"},
		{"a tag object of no object name", tags("refs/tags/t\x00tag\x00HEAD\x00commit\x00" + seedCommit + "\n"), "no object name"},
		{"a tag object of another length", tags("refs/tags/t\x00tag\x00" + seed256 + "\x00commit\x00" + seedCommit + "\n"), "two lengths"},
		{"a tag of a tree", tags("refs/tags/t\x00tree\x00" + seedBlob + "\x00\x00\n"), "names a tree, not a commit"},
		{"a tag of a tag of a tree", tags("refs/tags/t\x00tag\x00" + seedBlob + "\x00tree\x00" + seedBlob + "\n"), "names a tree, not a commit"},
		{"a commit with a peeled object", tags("refs/tags/t\x00commit\x00" + seedCommit + "\x00commit\x00" + seedCommit + "\n"), "names a commit, not a commit"},
		{"a tag of no object name", tags("refs/tags/t\x00commit\x00HEAD\x00\x00\n"), "no object name"},
		{"tags of two lengths", tags("refs/tags/a\x00commit\x00" + seedCommit + "\x00\x00\nrefs/tags/b\x00commit\x00" + seed256 + "\x00\x00\n"), "two lengths"},

		{"a base not ended by a newline", bases(seedCommit), "not ended by a newline"},
		{"an empty base line", bases(seedCommit + "\n\n"), "no object name"},
		{"a base that starts with -", bases("-" + seedCommit[1:] + "\n"), "no object name"},
		{"bases of two lengths", bases(seedCommit + "\n" + seed256 + "\n"), "two lengths"},
		{"a commit of the range not ended by a newline", rng(seedCommit), "not ended by a newline"},
		{"a commit of the range that is no name", rng("HEAD\n"), "no object name"},
		{"a commit of the range of another length", rng(seed256 + "\n"), "not of the range's length"},
		{"a commit of the range listed twice", rng(seedCommit + "\n" + seedCommit + "\n"), "listed twice"},
		{"an object name not ended by a newline", line(seedCommit), "not one line"},
		{"two object names for one", line(seedCommit + "\n" + seedCommit + "\n"), "not one line"},
		{"no object name for one", line(""), "not one line"},

		{"a commit with no header line", commits(seedCommit + " commit 3"), "not headed by a line"},
		{"a commit headed by another object", commits(seedBlob + " commit 3\nabc\n"), "does not head the commit"},
		{"a commit headed as a tree", commits(seedCommit + " tree 3\nabc\n"), "does not head the commit"},
		{"a commit git says is missing", commits(seedCommit + " missing\n"), "does not head the commit"},
		{"a commit longer than its bytes", commits(seedCommit + " commit 9\nabc\n"), "not of the size its line gives"},
		{"a commit shorter than its bytes", commits(seedCommit + " commit 2\nabc\n"), "not of the size its line gives"},
		{"a commit size of +3", commits(seedCommit + " commit +3\nabc\n"), "not of the size its line gives"},
		{"a commit size of 03", commits(seedCommit + " commit 03\nabc\n"), "not of the size its line gives"},
		{"bytes after the last commit", commits(seedCommit + " commit 3\nabc\nx"), "more than the commits"},
		{"one commit fewer than asked", commits(""), "not headed by a line"},

		{"a blob with no header line", blobs(seedBlob + " blob 2"), "not headed by a line"},
		{"a blob git says is missing", blobs(seedBlob + " missing\n"), "git has not the object"},
		{"a blob headed by another object", blobs(seedCommit + " blob 2\nhi\n"), "does not head the blob"},
		{"a blob headed as a tree", blobs(seedBlob + " tree 2\nhi\n"), "does not head the blob"},
		{"a blob of another size than its listing's", blobs(seedBlob + " blob 3\nhi!\n"), "the listing says 2"},
		{"a blob size of +2", blobs(seedBlob + " blob +2\nhi\n"), "the listing says 2"},
		{"a blob size of 02", blobs(seedBlob + " blob 02\nhi\n"), "the listing says 2"},
		{"a blob longer than its bytes", blobs(seedBlob + " blob 2\nh"), "not of the size its line gives"},
		{"a blob not ended by a newline", blobs(seedBlob + " blob 2\nhix"), "not of the size its line gives"},
		{"bytes after the last blob", blobs(seedBlob + " blob 2\nhi\nx"), "more than the blobs"},
	}
	for _, c := range cases {
		v, err := c.run()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error naming %q", c.name, err, c.want)
		}
		if err != nil && errors.Is(err, ErrHidden) {
			t.Errorf("%s: %v is ErrHidden, which only a message that cannot be read whole is", c.name, err)
		}
		if v != nil && !reflect.ValueOf(v).IsZero() {
			t.Errorf("%s: %+v answered beside %v", c.name, v, err)
		}
	}

	hidden := []struct{ name, obj string }{
		{"an encoding of ISO-8859-1", "tree " + seedBlob + "\nencoding ISO-8859-1\n\nr\xe9sum\xe9\n"},
		{"an encoding of utf-16", "tree " + seedBlob + "\nencoding utf-16\n\nx\n"},
		{"a NUL in the message", "tree " + seedBlob + "\n\nfirst\x00hidden\n"},
	}
	for _, h := range hidden {
		out := seedCommit + " commit " + strconv.Itoa(len(h.obj)) + "\n" + h.obj + "\n"
		msgs, err := parseCommits([]byte(out), oids(t, seedCommit))
		if !errors.Is(err, ErrHidden) || !strings.Contains(err.Error(), seedCommit) || msgs != nil {
			t.Errorf("%s: %+v, %v; want ErrHidden naming the commit, and no message", h.name, msgs, err)
		}
	}
	for _, enc := range []string{"UTF-8", "utf8", "Utf-8"} {
		obj := "tree " + seedBlob + "\nencoding " + enc + "\n\nm\n"
		out := seedCommit + " commit " + strconv.Itoa(len(obj)) + "\n" + obj + "\n"
		if msgs, err := parseCommits([]byte(out), oids(t, seedCommit)); err != nil || len(msgs) != 1 || msgs[0].Text != "m\n" {
			t.Errorf("the encoding %s: %+v, %v; want the message read", enc, msgs, err)
		}
	}
}

// TestTheIdentityReaderReadsWhatGitPrints: the identity reader's answers for what git config -z
// prints, literal for literal: the last of a key set twice, which half is missing, a value of
// spaces as missing, control characters and escape sequences taken out; and output not ended by
// NUL, a key that was not asked for and a value that is not UTF-8 refused.
//
// What it costs when this fails: a commit written as the first of two names git would not use, or
// as a name that draws as another on a terminal.
func TestTheIdentityReaderReadsWhatGitPrints(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, out, missing string
		want               Identity
	}{
		{"both", "user.name\nAda Example\x00user.email\nada@example.com\x00", "", Identity{Name: "Ada Example", Email: "ada@example.com"}},
		{"the last of a key set twice", "user.name\nAda\x00user.email\na@example.com\x00user.name\nGrace\x00", "", Identity{Name: "Grace", Email: "a@example.com"}},
		{"nothing", "", "user.name and user.email", Identity{}},
		{"a name with no value", "user.name\x00user.email\na@example.com\x00", "user.name", Identity{}},
		{"an email with no value", "user.name\nAda\x00user.email\x00", "user.email", Identity{}},
		{"a name of spaces", "user.name\n   \x00user.email\na@example.com\x00", "user.name", Identity{}},
		{"a newline in a value", "user.name\nAda\nExample\x00user.email\na@example.com\x00", "", Identity{Name: "AdaExample", Email: "a@example.com"}},
		{"escape sequences", "user.name\n\x1b[31mAda\x1b[0m\x00user.email\na@\x1b]0;t\x07example.com\x00", "", Identity{Name: "Ada", Email: "a@example.com"}},
	}
	for _, c := range cases {
		got, missing, err := parseIdentity([]byte(c.out))
		if err != nil || got != c.want || missing != c.missing {
			t.Errorf("%s: %+v, missing %q, %v; want %+v, missing %q", c.name, got, missing, err, c.want, c.missing)
		}
	}
	for _, bad := range []struct{ name, out, want string }{
		{"not ended by NUL", "user.name\nAda", "not ended by NUL"},
		{"a key not asked for", "core.editor\nvi\x00", "not asked for"},
		{"a value not UTF-8", "user.name\n\xff\x00", "not UTF-8"},
	} {
		if id, missing, err := parseIdentity([]byte(bad.out)); err == nil || !strings.Contains(err.Error(), bad.want) || id != (Identity{}) || missing != "" {
			t.Errorf("%s: %+v, missing %q, %v; want an error naming %q", bad.name, id, missing, err, bad.want)
		}
	}
}

// heldPath fails t when p is a path the readers should never answer.
func heldPath(t *testing.T, p string) {
	t.Helper()
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsFunc(p, unicode.IsControl) || strings.Contains(p, `\`) || !utf8.ValidString(p) {
		t.Fatalf("a path %q is empty, absolute, not UTF-8, or holds a control character or a backslash", p)
	}
	for part := range strings.SplitSeq(p, "/") {
		if part == "" || part == "." || part == ".." || strings.EqualFold(part, ".git") {
			t.Fatalf("a path %q has the part %q", p, part)
		}
	}
}

// heldOID fails t when s is not 40 or 64 lower-case hex digits.
func heldOID(t *testing.T, s string) {
	t.Helper()
	if len(s) != 40 && len(s) != 64 || strings.Trim(s, "0123456789abcdef") != "" {
		t.Fatalf("an object name %q is not 40 or 64 hex digits", s)
	}
}

// FuzzParseTree: whatever ls-tree prints, the reader does not panic, and each file it answers has
// a held path, an object name and a size of zero or more, each path after the one before it in
// git's order.
func FuzzParseTree(f *testing.F) {
	for _, seed := range []string{
		"100644 blob " + seedBlob + " 2\ta\x00100755 blob " + seedBlob + " 10\td/run.sh\x00",
		"120000 blob " + seedBlob + " 1\tlink\x00160000 commit " + seedCommit + " -\tsub\x00",
		"",
		"100644 blob " + seedBlob + " 2\ta",
		"100644 blob " + seedBlob + " 2\t../x\x00",
		"100644 blob " + seedBlob + " 2\t.git/config\x00",
		"100644 blob " + seedBlob + " 2\ta\x1b[31m\x00",
		"100644 blob " + seedBlob + " -1\ta\x00",
		"100644 blob " + seedBlob + " 02\ta\x00",
		"040000 tree " + seedBlob + " -\td\x00",
		"100644 commit " + seedBlob + " 2\ta\x00",
		"100644 blob " + seed256 + " 2\ta\x00100644 blob " + seedBlob + " 2\tb\x00",
		"100644 blob " + strings.ToUpper(seedBlob) + " 2\ta\x00",
		"100644 blob " + seedBlob + " 2\t\xff\x00",
		"100644 blob " + seedBlob + " 2\tzz\x00120000 blob " + seedBlob + " 1\tld\x00",
		"100644 blob " + seedBlob + " 2\ta\x00100644 blob " + seedBlob + " 2\ta\x00",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, out []byte) {
		files, err := parseTree(out)
		if err != nil {
			if files != nil {
				t.Fatalf("files %+v beside %v", files, err)
			}
			return
		}
		for i, e := range files {
			heldPath(t, e.Path)
			heldOID(t, e.Object)
			if e.Size < 0 || e.Submodule && (e.Size != 0 || e.Exec || e.Link) || e.Exec && e.Link {
				t.Fatalf("an entry %+v of no mode git gives", e)
			}
			if i > 0 && files[i-1].Path >= e.Path {
				t.Fatalf("%q after %q, out of git's order", e.Path, files[i-1].Path)
			}
		}
	})
}

// FuzzParseIndex: whatever ls-files prints, the reader does not panic; each file it answers has a
// held path and object name, at most once.
func FuzzParseIndex(f *testing.F) {
	for _, seed := range []string{
		"100644 " + seedBlob + " 2 0\ta\x00100755 " + seedBlob + " 0 0\tb/c\x00",
		"100644 " + seedBlob + " 2 1\ta\x00100644 " + seedBlob + " 2 2\ta\x00100644 " + seedBlob + " 2 3\ta\x00",
		"160000 " + seedCommit + " - 0\tsub\x00120000 " + seedBlob + " 1 0\tl\x00",
		"",
		"100644 " + seedBlob + " 2 0\ta\x00100644 " + seedBlob + " 2 0\ta\x00",
		"100644 " + seedBlob + " 2 4\ta\x00",
		"100644 " + seedBlob + " 2 00\ta\x00",
		"100644 " + seedBlob + " 2 0\ta\nb\x00",
		"100644 " + seedBlob + " 2 0\t/abs\x00",
		"100644 " + seedBlob + " - 0\ta\x00",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, out []byte) {
		files, unmerged, err := parseIndex(out)
		if err != nil {
			if files != nil || unmerged {
				t.Fatalf("files %+v, unmerged %v beside %v", files, unmerged, err)
			}
			return
		}
		seen := map[string]bool{}
		for _, e := range files {
			heldPath(t, e.Path)
			heldOID(t, e.Object)
			if seen[e.Path] {
				t.Fatalf("the path %q twice", e.Path)
			}
			seen[e.Path] = true
		}
	})
}

// FuzzParseTags: whatever for-each-ref prints, the reader does not panic, and each tag it answers
// has a held name and the object name of a commit.
func FuzzParseTags(f *testing.F) {
	for _, seed := range []string{
		"refs/tags/v1\x00commit\x00" + seedCommit + "\x00\x00\nrefs/tags/v2\x00tag\x00" + seedBlob + "\x00commit\x00" + seedCommit + "\n",
		"refs/tags/release/v1\x00commit\x00" + seedCommit + "\x00\x00\n",
		"",
		"refs/tags/t\x00tree\x00" + seedBlob + "\x00\x00\n",
		"refs/tags/t\x00tag\x00" + seedBlob + "\x00tree\x00" + seedBlob + "\n",
		"refs/heads/main\x00commit\x00" + seedCommit + "\x00\x00\n",
		"refs/tags/\x00commit\x00" + seedCommit + "\x00\x00\n",
		"refs/tags/v1\x00commit\x00" + seedCommit + "\x00\x00",
		"refs/tags/v1\x00commit\x00" + seedCommit + "\n",
		"refs/tags/a\x1bb\x00commit\x00" + seedCommit + "\x00\x00\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, out []byte) {
		tags, err := parseTags(out)
		if err != nil {
			if tags != nil {
				t.Fatalf("tags %+v beside %v", tags, err)
			}
			return
		}
		for _, tag := range tags {
			heldPath(t, tag.Name)
			heldOID(t, tag.Commit)
		}
	})
}

// FuzzParseBases: whatever merge-base prints, the reader does not panic, and each base it answers
// is an object name of one length.
func FuzzParseBases(f *testing.F) {
	for _, seed := range []string{
		seedCommit + "\n", seedCommit + "\n" + seedBlob + "\n", "", seedCommit, seedCommit + "\n\n",
		seed256 + "\n" + seedCommit + "\n", "-" + seedCommit[1:] + "\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, out []byte) {
		bases, err := parseBases(out)
		if err != nil {
			if bases != nil {
				t.Fatalf("bases %+v beside %v", bases, err)
			}
			return
		}
		for _, b := range bases {
			heldOID(t, b.text)
			if !b.ok(OID()) || len(b.text) != len(bases[0].text) {
				t.Fatalf("bases of two lengths or of no OID: %+v", bases)
			}
		}
	})
}

// FuzzParseRange: whatever rev-list prints, the reader does not panic, and each commit it answers
// is an object name of the range's length, once.
func FuzzParseRange(f *testing.F) {
	for _, seed := range []string{seedCommit + "\n" + seedBlob + "\n", "", seedCommit, seedCommit + "\n" + seedCommit + "\n", seed256 + "\n"} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, out []byte) {
		ids, err := parseRange(out, 40)
		if err != nil {
			if ids != nil {
				t.Fatalf("commits %+v beside %v", ids, err)
			}
			return
		}
		seen := map[string]bool{}
		for _, id := range ids {
			if !id.ok(OID()) || len(id.text) != 40 || seen[id.text] {
				t.Fatalf("a commit %q of no OID, of another length, or twice", id.text)
			}
			seen[id.text] = true
		}
	})
}

// FuzzParseCommits: whatever cat-file --batch prints for one commit, the reader does not panic, and
// it answers that one commit's message, holding no NUL, or ErrHidden or another error and nothing.
func FuzzParseCommits(f *testing.F) {
	for _, seed := range []string{
		seedCommit + " commit 7\n\n\nfirst\n\n",
		seedCommit + " commit 8\n\n\nfir\x00t\n\n",
		seedCommit + " commit 22\nencoding latin1\n\nr\xe9s\n\n",
		seedCommit + " commit 3\nab",
		seedCommit + " commit +3\nabc\n",
		seedCommit + " missing\n",
		"",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, out []byte) {
		msgs, err := parseCommits(out, []Value{{kind: OID(), text: seedCommit}})
		if err != nil {
			if msgs != nil {
				t.Fatalf("messages %+v beside %v", msgs, err)
			}
			return
		}
		if len(msgs) != 1 || msgs[0].Commit != seedCommit || strings.IndexByte(msgs[0].Text, 0) >= 0 {
			t.Fatalf("messages %+v for one commit", msgs)
		}
	})
}

// FuzzParseBlobs: whatever cat-file --batch prints for one file of 2 bytes, the reader does not
// panic, and it answers that file's 2 bytes, or an error and nothing.
func FuzzParseBlobs(f *testing.F) {
	for _, seed := range []string{
		seedBlob + " blob 2\nhi\n", seedBlob + " missing\n", seedBlob + " blob 3\nhi!\n", seedBlob + " blob 2\nh",
		seedBlob + " blob 02\nhi\n", seedBlob + " blob 2\nhi\nx", "",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, out []byte) {
		blobs, err := parseBlobs(out, []Entry{{Path: "a", Object: seedBlob, Size: 2}})
		if err != nil {
			if blobs != nil {
				t.Fatalf("blobs %q beside %v", blobs, err)
			}
			return
		}
		if len(blobs) != 1 || len(blobs[0]) != 2 {
			t.Fatalf("blobs %q for one file of 2 bytes", blobs)
		}
	})
}

// FuzzParseIdentity: whatever git config prints, the reader does not panic, and an identity it
// answers is two non-empty lines with no control character.
func FuzzParseIdentity(f *testing.F) {
	for _, seed := range []string{
		"user.name\nAda Example\x00user.email\nada@example.com\x00",
		"user.name\nAda\x00user.email\na@example.com\x00user.name\nGrace\x00",
		"",
		"user.name\x00",
		"user.name\n\x1b[31mAda\x1b[0m\x00user.email\na@\x1b]0;t\x07example.com\x00",
		"user.name\nAda\r\nuser.email\nx\x00user.email\ny\x00",
		"core.editor\nvi\x00",
		"user.name\nAda",
		"\x00\x00\x00",
		"user.name\n\xff\xfe\x00",
		"user.name\n\u202eadA\x00user.email\na@example.com\x00",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, out []byte) {
		id, missing, err := parseIdentity(out)
		if err != nil || missing != "" {
			if id != (Identity{}) {
				t.Fatalf("an identity %+v beside missing %q or %v", id, missing, err)
			}
			return
		}
		for _, v := range []string{id.Name, id.Email} {
			if v == "" || v != strings.TrimSpace(v) || strings.ContainsFunc(v, unicode.IsControl) {
				t.Fatalf("an identity half %q is empty, padded or holds a control character", v)
			}
		}
	})
}

// FuzzRev: whatever a caller hands as a rev, Rev does not panic, and a rev it passes cannot be read
// as an option or as more than a name, and passes again at the slot.
func FuzzRev(f *testing.F) {
	for _, seed := range []string{
		"v1", "main", "release/v1.2", seedCommit, "-n", "--output=x", "v1..v2", "v1^", "v1~1", "HEAD@{1}", "v1:a",
		":/x", "a b", "a\x00b", "/abs", ".hidden", "x.lock", "x/", "a//b", "a/.b", "\x1b[31m", "é",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := Rev().Value(s)
		if err != nil {
			if !errors.Is(err, ErrBadRev) {
				t.Fatalf("Rev %q refused with %v, not ErrBadRev", s, err)
			}
			return
		}
		if v.text != s || !v.ok(Rev()) {
			t.Fatalf("Rev %q = %+v", s, v)
		}
		if strings.HasPrefix(s, "-") || strings.ContainsAny(s, " \t\n\x00:^~?*[\\") || strings.Contains(s, "..") || strings.Contains(s, "@{") {
			t.Fatalf("the rev %q passed and could be read as more than a name", s)
		}
		if strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII || unicode.IsControl(r) }) {
			t.Fatalf("the rev %q passed with a byte that is not printable ASCII", s)
		}
	})
}

// FuzzTagName: whatever name a caller hands as a tag, TagName does not panic, and a name it passes
// is a rev Rev passes that names one tag: not HEAD, not @, and no ref of another kind.
func FuzzTagName(f *testing.F) {
	for _, seed := range []string{"v1", "v1.2.0", "release/v1", "HEAD", "@", "refs/heads/main", "refs/tags/v1", "-n", "v1..v2", "v1^{}", seedCommit} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := TagName().Value(s)
		if err != nil {
			return
		}
		if v.text != s || !v.ok(TagName()) {
			t.Fatalf("TagName %q = %+v", s, v)
		}
		if _, err := Rev().Value(s); err != nil {
			t.Fatalf("the tag %q passed, and Rev refuses it: %v", s, err)
		}
		if s == "HEAD" || s == "@" || strings.HasPrefix(s, "refs/") {
			t.Fatalf("the tag %q passed and names no tag", s)
		}
	})
}

// FuzzPath: whatever path a caller hands, Path does not panic, and a path it passes is absolute,
// clean, UTF-8 and free of control characters, and passes again.
func FuzzPath(f *testing.F) {
	for _, seed := range []string{
		"/work/scratch/git", "/", "relative", "/a/../b", "/a/./b", "/a//b", "/a/", "/a\x00b", "/a\nb", "\x1b[31m", "/é", "",
		`C:\work\git`, `\\host\share\git`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := Path().Value(s)
		if err != nil {
			if !errors.Is(err, ErrBadPath) {
				t.Fatalf("Path %q refused with %v, not ErrBadPath", s, err)
			}
			return
		}
		if v.text != s || !v.ok(Path()) {
			t.Fatalf("Path %q = %+v", s, v)
		}
		if !filepath.IsAbs(s) || filepath.Clean(s) != s || !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
			t.Fatalf("the path %q passed and is not absolute, clean, UTF-8 and free of control characters", s)
		}
	})
}

// FuzzOID: whatever text a caller hands as an object name, OID does not panic, and a name it passes
// is 40 or 64 lower-case hex digits.
func FuzzOID(f *testing.F) {
	for _, seed := range []string{seedCommit, seed256, strings.ToUpper(seedCommit), seedCommit[1:], seedCommit + "0", "", "-" + seedCommit[1:]} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := OID().Value(s)
		if err != nil {
			if !errors.Is(err, ErrValue) {
				t.Fatalf("OID %q refused with %v, not ErrValue", s, err)
			}
			return
		}
		if v.text != s || !v.ok(OID()) {
			t.Fatalf("OID %q = %+v", s, v)
		}
		heldOID(t, s)
	})
}

// FuzzParseVersion: whatever git version prints, the reader does not panic, and a version it
// answers is one line of three numbers git printed.
func FuzzParseVersion(f *testing.F) {
	for _, seed := range []string{
		"git version 2.56.0\n", "git version 2.39.5 (Apple Git-154)\n", "git version 2.40.1.windows.1\n", "git version 2.45.0.rc1\n",
		"git version 2.56\n", "git version 2.56.0", "2.56.0\n", "git version 99999.0.0\n", "git version 2.56.0\nmore\n", "",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, out []byte) {
		v, err := parseVersion(out)
		if err != nil {
			return
		}
		if v.major < 0 || v.minor < 0 || v.patch < 0 || !strings.HasPrefix(string(out), "git version "+v.text) {
			t.Fatalf("parseVersion(%q) = %+v", out, v)
		}
	})
}
