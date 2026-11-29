package gitrun

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The readers of what gitrun's verbs print. Each reads git's output whole, on its parsed form, and
// answers nothing but an error for output git does not print: a record cut short, a field of the
// wrong form, an object name of another length, a path a tree may not hold, or bytes left over.
// What git prints is text from the repository, so no reader trusts a field it has not checked.

// Entry is one regular file, symbolic link or submodule of a tree or of the index.
type Entry struct {
	// Path is the entry's path in the tree: relative and slash-separated, UTF-8, at most 4096
	// bytes, with no empty, "." or ".." part, no part that is .git in any case, and no control
	// character or backslash.
	Path string
	// Object is the entry's object name: a blob's, or for a submodule the commit it names.
	Object string
	// Size is the blob's size in bytes, and for a link the length of the path it names. A
	// submodule's is 0.
	Size int64
	// Exec is a regular file git runs: mode 100755.
	Exec bool
	// Link is a symbolic link: mode 120000.
	Link bool
	// Submodule is a submodule: mode 160000, with Object the commit it names.
	Submodule bool
}

// Tag is one tag and the commit it names, a tag of a tag peeled to its commit.
type Tag struct {
	// Name is the tag's name, its ref without refs/tags/, a name TagName takes.
	Name string
	// Commit is the object name of the commit the tag names.
	Commit string
}

// Message is one commit's message, as its object stores it.
type Message struct {
	// Commit is the commit's object name.
	Commit string
	// Text is the bytes after the header's blank line, as stored. Its header names UTF-8 or no
	// encoding, but neither git nor the reader checks that the bytes are UTF-8.
	Text string
}

// Identity is who a repository's configuration says commits: user.name and user.email, each one
// line with its control characters and escape sequences taken out.
type Identity struct {
	Name, Email string
}

// Commit is one commit and its parents, as rev-list --parents prints them.
type Commit struct {
	// ID is the commit's object name.
	ID string
	// Parents is the object names of its parents, in the commit's order: none for a root commit,
	// two or more for a merge.
	Parents []string
}

// maxTreePath is the longest path of a tree a reader answers.
const maxTreePath = 4096

// checkTreePath holds a path git printed for a tree or the index to what Entry promises:
// relative and slash-separated, UTF-8, at most 4096 bytes, no empty, "." or ".." part, no part
// that is .git in any case, and no control character or backslash, which a terminal or another
// system would read as more than a name.
func checkTreePath(p string) error {
	if p == "" || len(p) > maxTreePath || !utf8.ValidString(p) {
		return fmt.Errorf("%q is no path of a tree", clip(p))
	}
	if strings.ContainsFunc(p, func(r rune) bool { return unicode.IsControl(r) || r == '\\' }) {
		return fmt.Errorf("the path %q holds a control character or a backslash", clip(p))
	}
	for part := range strings.SplitSeq(p, "/") {
		if part == "" || part == "." || part == ".." || strings.EqualFold(part, ".git") {
			return fmt.Errorf("the path %q has the part %q", clip(p), clip(part))
		}
	}
	return nil
}

// oidValue is s as a Value of OID, or the error OID gives.
func oidValue(s string) (Value, error) {
	return OID().Value(s)
}

// parseOIDLine reads one object name ended by a newline, and nothing else.
func parseOIDLine(out []byte) (Value, error) {
	line, ok := bytes.CutSuffix(out, []byte{'\n'})
	if !ok || bytes.IndexByte(line, '\n') >= 0 {
		return Value{}, fmt.Errorf("%q is not one line", clip(string(out)))
	}
	return oidValue(string(line))
}

// parseBases reads what merge-base --all prints: object names of one length, each ended by a
// newline. None is an empty list.
func parseBases(out []byte) ([]Value, error) {
	return parseOIDLines(out, "a merge base", "the merge bases")
}

// parseOIDLines reads object names of one length, each ended by a newline, and nothing else; one
// and many name a line and the lines in an error.
func parseOIDLines(out []byte, one, many string) ([]Value, error) {
	var ids []Value
	for len(out) > 0 {
		end := bytes.IndexByte(out, '\n')
		if end < 0 {
			return nil, errors.New(one + " is not ended by a newline")
		}
		v, err := oidValue(string(out[:end]))
		if err != nil {
			return nil, err
		}
		if len(ids) > 0 && len(v.text) != len(ids[0].text) {
			return nil, errors.New(many + " are object names of two lengths")
		}
		ids = append(ids, v)
		out = out[end+1:]
	}
	return ids, nil
}

// parseSize reads a blob's size: decimal digits, no sign, no leading zero.
func parseSize(s string) (int64, error) {
	if s == "" || len(s) > 18 || s[0] == '0' && len(s) > 1 {
		return 0, fmt.Errorf("%q is no size", clip(s))
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("%q is no size", clip(s))
		}
	}
	return strconv.ParseInt(s, 10, 64)
}

// records splits NUL-ended records; output not ended by NUL is an error.
func records(out []byte) ([][]byte, error) {
	if len(out) == 0 {
		return nil, nil
	}
	if out[len(out)-1] != 0 {
		return nil, errors.New("a record is not ended by NUL")
	}
	return bytes.Split(out[:len(out)-1], []byte{0}), nil
}

// fileOf reads the fields every listing shares, a mode, an object name and a size, and answers the
// entry when the mode is a regular file's, a link's (120000) or a submodule's (160000), the link
// and the submodule marked so. Only a submodule's size is "-", and its entry's size is 0. width is
// the length of the listing's object names, set by its first.
func fileOf(mode, oid, size, path string, width *int) (Entry, error) {
	v, err := oidValue(oid)
	if err != nil {
		return Entry{}, err
	}
	if *width == 0 {
		*width = len(v.text)
	}
	if len(v.text) != *width {
		return Entry{}, errors.New("the object names are of two lengths")
	}
	if err := checkTreePath(path); err != nil {
		return Entry{}, err
	}
	if mode == "160000" {
		if size != "-" {
			return Entry{}, fmt.Errorf("the submodule %q has a size", path)
		}
		return Entry{Path: path, Object: v.text, Submodule: true}, nil
	}
	n, err := parseSize(size)
	if err != nil {
		return Entry{}, err
	}
	switch mode {
	case "100644", "100755":
		return Entry{Path: path, Object: v.text, Size: n, Exec: mode == "100755"}, nil
	case "120000":
		return Entry{Path: path, Object: v.text, Size: n, Link: true}, nil
	}
	return Entry{}, fmt.Errorf("the mode %q is no mode of a file", clip(mode))
}

// treeType is the type ls-tree prints beside each mode a tree's file may have.
func treeType(mode string) string {
	switch mode {
	case "100644", "100755", "120000":
		return "blob"
	case "160000":
		return "commit"
	}
	return ""
}

// parseTree reads what ls-tree -r -z --long prints: records of "mode type object size" with the
// size padded by spaces, a tab and the path, each ended by NUL. -z is what leaves the path unquoted
// in this form; --format's %(path) quotes it whatever -z says, so the listing is not read with
// --format. It answers the regular files, the links and the submodules, in git's order.
//
// git's order is the paths' bytes, each path after the one before it, and every lookup in a
// listing searches it so. A listing out of that order, a hand-made tree's, is refused, naming the
// first path out of place: a search would miss what it holds, and a write over the tree would miss
// a link it never found.
func parseTree(out []byte) ([]Entry, error) {
	recs, err := records(out)
	if err != nil {
		return nil, err
	}
	var files []Entry
	width := 0
	for _, rec := range recs {
		head, path, ok := strings.Cut(string(rec), "\t")
		f := strings.Fields(head)
		if !ok || len(f) != 4 {
			return nil, fmt.Errorf("%q is no record of a tree", clip(string(rec)))
		}
		if want := treeType(f[0]); want == "" || f[1] != want {
			return nil, fmt.Errorf("the mode %q and the type %q are no file of a tree", clip(f[0]), clip(f[1]))
		}
		e, err := fileOf(f[0], f[2], f[3], path, &width)
		if err != nil {
			return nil, err
		}
		if n := len(files); n > 0 && files[n-1].Path >= e.Path {
			return nil, fmt.Errorf("the tree lists %q after %q, out of git's order", clip(e.Path), clip(files[n-1].Path))
		}
		files = append(files, e)
	}
	return files, nil
}

// parseIndex reads what ls-files -z --format='%(objectmode) %(objectname) %(objectsize)
// %(stage)%x09%(path)' prints: records of "mode object size stage", a tab and the path, each ended
// by NUL. The output of ls-files -s, which has no size, is refused. It answers the regular files, the links and the submodules at stage 0,
// and whether any path is at another stage, a merge in progress.
func parseIndex(out []byte) (files []Entry, unmerged bool, err error) {
	recs, err := records(out)
	if err != nil {
		return nil, false, err
	}
	width := 0
	seen := map[string]bool{}
	for _, rec := range recs {
		head, path, ok := strings.Cut(string(rec), "\t")
		f := strings.Split(head, " ")
		if !ok || len(f) != 4 || len(f[3]) != 1 || f[3][0] < '0' || f[3][0] > '3' {
			return nil, false, fmt.Errorf("%q is no record of the index", clip(string(rec)))
		}
		e, err := fileOf(f[0], f[1], f[2], path, &width)
		if err != nil {
			return nil, false, err
		}
		if f[3] != "0" {
			unmerged = true
			continue
		}
		if seen[path] {
			return nil, false, fmt.Errorf("the index holds %q twice", path)
		}
		seen[path] = true
		files = append(files, e)
	}
	return files, unmerged, nil
}

// parseRange reads what rev-list prints for a range: one full object name of width digits a line,
// each once. None is an empty list.
func parseRange(out []byte, width int) ([]Value, error) {
	var ids []Value
	seen := map[string]bool{}
	for len(out) > 0 {
		end := bytes.IndexByte(out, '\n')
		if end < 0 {
			return nil, errors.New("a commit of the range is not ended by a newline")
		}
		c, err := oidValue(string(out[:end]))
		if err != nil {
			return nil, err
		}
		out = out[end+1:]
		if len(c.text) != width {
			return nil, fmt.Errorf("the commit %s is not of the range's length", c.text)
		}
		if seen[c.text] {
			return nil, fmt.Errorf("the commit %s is listed twice", c.text)
		}
		seen[c.text] = true
		ids = append(ids, c)
	}
	return ids, nil
}

// parseCommits reads what cat-file --batch prints for the commits ids, in their order: for each a
// line of its name, "commit" and its size, then its object's bytes and a newline. A message is the
// bytes after the header's blank line, as stored. A message under a header that names an encoding
// other than UTF-8, or one holding a NUL, is ErrHidden naming the commit.
func parseCommits(out []byte, ids []Value) ([]Message, error) {
	msgs := make([]Message, 0, len(ids))
	for _, id := range ids {
		end := bytes.IndexByte(out, '\n')
		if end < 0 {
			return nil, errors.New("an object is not headed by a line")
		}
		f := strings.Split(string(out[:end]), " ")
		if len(f) != 3 || f[0] != id.text || f[1] != "commit" {
			return nil, fmt.Errorf("%q does not head the commit %s", clip(string(out[:end])), id.text)
		}
		size, err := parseSize(f[2])
		if err != nil || size >= int64(len(out)-end-1) || out[end+1+int(size)] != '\n' {
			return nil, fmt.Errorf("the commit %s is not of the size its line gives", id.text)
		}
		text, err := stored(out[end+1 : end+1+int(size)])
		if err != nil {
			return nil, fmt.Errorf("%w: the commit %s: %w", errHidden, id.text, err)
		}
		msgs = append(msgs, Message{Commit: id.text, Text: text})
		out = out[end+2+int(size):]
	}
	if len(out) > 0 {
		return nil, errors.New("more than the commits asked for was printed")
	}
	return msgs, nil
}

// parseBlobs reads what cat-file --batch prints for the files named on its stdin: for each, in
// order, a line of the object's name, "blob" and its size, the content, and a newline. A file git
// says is missing is an error, never an empty file; a line that names another object or type than
// the file's, a size other than the listing's, or a size the bytes that follow do not carry, is an
// error, and so are bytes left after the last file.
func parseBlobs(out []byte, files []Entry) ([][]byte, error) {
	blobs := make([][]byte, 0, len(files))
	for _, f := range files {
		end := bytes.IndexByte(out, '\n')
		if end < 0 {
			return nil, errors.New("an object is not headed by a line")
		}
		fields := strings.Split(string(out[:end]), " ")
		if len(fields) == 2 && fields[0] == f.Object && fields[1] == "missing" {
			return nil, fmt.Errorf("git has not the object %s the tree lists for %q", f.Object, f.Path)
		}
		if len(fields) != 3 || fields[0] != f.Object || fields[1] != "blob" {
			return nil, fmt.Errorf("%q does not head the blob %s", clip(string(out[:end])), f.Object)
		}
		size, err := parseSize(fields[2])
		if err != nil || size != f.Size {
			return nil, fmt.Errorf("%q is %q bytes, and the listing says %d", f.Path, clip(fields[2]), f.Size)
		}
		if size >= int64(len(out)-end-1) || out[end+1+int(size)] != '\n' {
			return nil, fmt.Errorf("the blob %s is not of the size its line gives", f.Object)
		}
		// a copy, never nil: an empty file is an empty slice
		blobs = append(blobs, append([]byte{}, out[end+1:end+1+int(size)]...))
		out = out[end+2+int(size):]
	}
	if len(out) > 0 {
		return nil, errors.New("more than the blobs asked for was printed")
	}
	return blobs, nil
}

// stored is the message of a commit object: the bytes after the first blank line, as they are. A
// header that names an encoding other than UTF-8, which git reads as utf-8 or utf8 in any case, or
// a NUL in the message, is an error.
func stored(obj []byte) (string, error) {
	head, msg, _ := bytes.Cut(obj, []byte("\n\n"))
	for line := range bytes.SplitSeq(head, []byte("\n")) {
		enc, ok := bytes.CutPrefix(line, []byte("encoding "))
		if ok && !strings.EqualFold(string(enc), "utf-8") && !strings.EqualFold(string(enc), "utf8") {
			return "", fmt.Errorf("its header names the encoding %q, and its message is read only as stored, in UTF-8", clip(string(enc)))
		}
	}
	if bytes.IndexByte(msg, 0) >= 0 {
		return "", errors.New("its message holds a NUL, at which git log stops")
	}
	return string(msg), nil
}

// tagsPrefix is where every tag's ref is.
const tagsPrefix = "refs/tags/"

// parseTags reads what for-each-ref prints for refs/tags with the format
// %(refname)%00%(objecttype)%00%(objectname)%00%(*objecttype)%00%(*objectname): lines of the ref,
// its object's type and name, and the peeled type and name, separated by NUL. A tag of a commit is
// that commit; a tag of a tag is the commit git peels it to, which git 2.44 and later peel to the
// end, and git 2.38 to 2.43 one level, so a tag of a tag of a commit there reads as a tag of a tag
// and is refused. A tag whose name TagName refuses, though git can store it (-x, @), or that peels
// to anything but a commit, is an error naming it.
func parseTags(out []byte) ([]Tag, error) {
	var tags []Tag
	width := 0
	for len(out) > 0 {
		end := bytes.IndexByte(out, '\n')
		if end < 0 {
			return nil, errors.New("a tag is not ended by a newline")
		}
		f := strings.Split(string(out[:end]), "\x00")
		out = out[end+1:]
		if len(f) != 5 {
			return nil, fmt.Errorf("%q is no line of the tags", clip(f[0]))
		}
		name, ok := strings.CutPrefix(f[0], tagsPrefix)
		if !ok || checkTreePath(name) != nil || checkTag(name) != nil {
			return nil, fmt.Errorf("%q is no tag's ref", clip(f[0]))
		}
		commit, err := peeled(name, f[1:], &width)
		if err != nil {
			return nil, err
		}
		tags = append(tags, Tag{Name: name, Commit: commit})
	}
	return tags, nil
}

// peeled is the commit of the tag name from its type, object, peeled type and peeled object.
func peeled(name string, f []string, width *int) (string, error) {
	typ, oid := f[0], f[1]
	switch {
	case typ == "commit" && f[2] == "" && f[3] == "":
	case typ == "tag" && f[2] == "commit":
		if err := sameWidth(oid, width); err != nil {
			return "", err
		}
		oid = f[3]
	case typ == "tag":
		return "", fmt.Errorf("the tag %q names a %s, not a commit", name, clip(f[2]))
	default:
		return "", fmt.Errorf("the tag %q names a %s, not a commit", name, clip(typ))
	}
	if err := sameWidth(oid, width); err != nil {
		return "", err
	}
	return oid, nil
}

// sameWidth checks oid is an object name of the listing's length, the first name setting it.
func sameWidth(oid string, width *int) error {
	if _, err := oidValue(oid); err != nil {
		return err
	}
	if *width == 0 {
		*width = len(oid)
	}
	if len(oid) != *width {
		return errors.New("the object names are of two lengths")
	}
	return nil
}

// parseParents reads what rev-list --parents prints: a line a commit, its object name and then its
// parents', one space apart, every name of one length. None is an empty list.
func parseParents(out []byte) ([]Commit, error) {
	commits := []Commit{}
	width := 0
	for len(out) > 0 {
		line, rest, ok := bytes.Cut(out, []byte{'\n'})
		if !ok {
			return nil, errors.New("a commit is not ended by a newline")
		}
		var c Commit
		for i, f := range strings.Split(string(line), " ") {
			if err := sameWidth(f, &width); err != nil {
				return nil, err
			}
			if i == 0 {
				c.ID = f
				continue
			}
			c.Parents = append(c.Parents, f)
		}
		commits = append(commits, c)
		out = rest
	}
	return commits, nil
}

// parseMergeHead reads the MERGE_HEAD file: one object name or more, of one length, each ended by
// a newline.
func parseMergeHead(data []byte) ([]string, error) {
	ids, err := parseOIDLines(data, "a line", "the file")
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, errors.New("it names no commit")
	}
	heads := make([]string, len(ids))
	for i, id := range ids {
		heads[i] = id.text
	}
	return heads, nil
}

// parseWork reads what hash-object --stdin-paths prints for n paths: n object names of one length,
// each ended by a newline, and nothing else.
func parseWork(out []byte, n int) ([]Value, error) {
	ids, err := parseOIDLines(out, "an object name", "the work tree's names")
	if err != nil {
		return nil, err
	}
	if len(ids) != n {
		return nil, fmt.Errorf("%d object names for %d paths", len(ids), n)
	}
	return ids, nil
}
