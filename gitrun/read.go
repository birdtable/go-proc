package gitrun

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
)

// The read API: what a caller asks of a repository, each method running only gitrun's own verbs,
// held to the rules a caller's Verb is (Verb). root is the absolute, clean top folder of a work
// tree, a Path; rev is a revision Rev takes, or "" for the index where a method says so. Each
// method checks what it is handed on its parsed form before anything runs: a root that is no Path
// is ErrBadPath, a rev Rev refuses ErrBadRev, a path of a tree checkTreePath refuses ErrBadPath.
//
// Every method starts the git WithCheck answers, once. A method that reads objects is Ready first,
// so on a git before 2.38, or before 2.44 in a repository that names a promisor remote, it is a
// *NotReady and nothing else runs; nothing is ever fetched, and an object the repository lacks is a
// failure. A read a shallow clone cannot answer is a *NotReady, Shallow. A rev that names no commit
// is a *Missing (ErrNoRev). A run that fails, ends at its deadline or its cap, or prints what its
// verb does not print, is a *Failed naming what was being done, which unwraps to the run's error;
// a WithCheck error is answered as the check gave it.

// session is one call of a read method: the path the check answered, the root, and whether Ready
// has passed in it, and on which band.
type session struct {
	g      *Git
	path   string
	dir    string
	ready  bool
	noLazy bool
}

// open checks root and asks the check for the path, once, and for a method that reads objects
// is Ready.
func (g *Git) open(ctx context.Context, root string, objects bool) (*session, error) {
	if err := checkPath(root); err != nil {
		return nil, fmt.Errorf("the root: %w", err)
	}
	path, err := g.program(ctx)
	if err != nil {
		return nil, err
	}
	s := &session{g: g, path: path, dir: root}
	if objects {
		if err := s.beReady(ctx); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// beReady is Ready in the session's root, read once.
func (s *session) beReady(ctx context.Context) error {
	if s.ready {
		return nil
	}
	b, err := s.g.ready(ctx, s.path, s.dir, false)
	if err != nil {
		return err
	}
	s.ready, s.noLazy = true, b == bandNoLazy
	return nil
}

// run runs v, one of gitrun's own verbs, in the session's root: held, fitted and filled as Run
// holds a caller's, and an Objects verb only once Ready has passed.
func (s *session) run(ctx context.Context, v Verb, in Input, vals ...Value) ([]byte, error) {
	if err := held(v); err != nil {
		return nil, err
	}
	if err := fits(v, in); err != nil {
		return nil, err
	}
	rest, err := fill(v, vals)
	if err != nil {
		return nil, err
	}
	if v.Objects {
		if err := s.beReady(ctx); err != nil {
			return nil, err
		}
	}
	return s.g.start(ctx, s.path, s.dir, v, in, argv(v, in, rest, v.Objects && s.noLazy))
}

// answer is a *Failed of what, for err; a *NotReady is answered as it is.
func answer(what string, err error) error {
	if nr, ok := errors.AsType[*NotReady](err); ok {
		return nr
	}
	return &Failed{What: what, Err: err}
}

// silent is whether err is an exit 1 with nothing on stderr: git config with no key that matches,
// rev-parse -q of a name that names nothing, merge-base of commits with no base.
func silent(err error) bool {
	ex, ok := errors.AsType[*Exited](err)
	return ok && ex.Code == 1 && len(ex.Stderr) == 0
}

// lacking is the answer of a read that failed: in a shallow clone, where git exits 128 on an object
// past the cut, a *NotReady; anywhere else, a *Failed of what.
func (s *session) lacking(ctx context.Context, what string, err error) error {
	if ex, ok := errors.AsType[*Exited](err); ok && ex.Code == 128 {
		if serr := s.notShallow(ctx); serr != nil {
			if nr, ok := errors.AsType[*NotReady](serr); ok {
				return nr
			}
		}
	}
	return answer(what, err)
}

// notShallow is nil in a repository that is not a shallow clone, and a *NotReady in one that is.
func (s *session) notShallow(ctx context.Context) error {
	out, err := s.run(ctx, verbShallow(), Input{})
	if err != nil {
		return answer("git rev-parse --is-shallow-repository failed", err)
	}
	switch string(out) {
	case "false\n":
		return nil
	case "true\n":
		return &NotReady{Reason: Shallow}
	}
	return &Failed{What: "git rev-parse --is-shallow-repository printed what it does not print", Err: fmt.Errorf("%q", clip(string(out)))}
}

// commitOf is the kind of a revision written as the commit it names: rev-parse peels it with
// ^{commit}, so a tag's object answers its commit and a tree or a blob answers nothing. A kind of
// NewKind's is matched at its slot as the one made, so a run makes one and gives it to both the
// value and the verb.
func commitOf() Kind {
	return NewKind("rev", checkRev, func(s string) string { return s + "^{commit}" })
}

// rev is s as a Value of Rev, which the caller gets ErrBadRev for.
func rev(s string) (Value, error) {
	return Rev().Value(s)
}

// resolve is the full object name of the commit r names. A rev that names none is a *Missing, or a
// *NotReady in a shallow clone, where it may be past the cut: rev-parse --verify exits 1 for it,
// saying nothing under -q for a name that names nothing, and a line for one that names an object
// of another type, a tree or a blob, which ^{commit} does not peel.
func (s *session) resolve(ctx context.Context, r Value) (Value, error) {
	kind := commitOf()
	c, err := kind.Value(r.text)
	if err != nil {
		return Value{}, err
	}
	out, err := s.run(ctx, verbResolve(kind), Input{}, c)
	if ex, ok := errors.AsType[*Exited](err); ok && ex.Code == 1 {
		if err := s.notShallow(ctx); err != nil {
			return Value{}, err
		}
		return Value{}, &Missing{Rev: r.text}
	}
	if err != nil {
		return Value{}, answer("git rev-parse failed", err)
	}
	id, err := parseOIDLine(out)
	if err != nil {
		return Value{}, &Failed{What: "git rev-parse printed what it does not print", Err: err}
	}
	return id, nil
}

// Who answers who the repository's configuration, and the account's under WithHome, says commits:
// user.name and user.email. Neither set, or one half set empty, is a *NotReady, NoIdentity, naming
// what is missing. It reads no object.
func (g *Git) Who(ctx context.Context, root string) (Identity, error) {
	s, err := g.open(ctx, root, false)
	if err != nil {
		return Identity{}, err
	}
	out, err := s.run(ctx, verbWho(), Input{})
	if silent(err) {
		return Identity{}, &NotReady{Reason: NoIdentity, Missing: "user.name and user.email"}
	}
	if err != nil {
		return Identity{}, answer("git config could not be read", err)
	}
	id, missing, err := parseIdentity(out)
	switch {
	case err != nil:
		return Identity{}, &Failed{What: "git config printed what it does not print", Err: err}
	case missing != "":
		return Identity{}, &NotReady{Reason: NoIdentity, Missing: missing}
	}
	return id, nil
}

// Resolve answers the full object name of the commit rev names, a tag's object peeled to its commit.
// A rev that names no commit is a *Missing.
func (g *Git) Resolve(ctx context.Context, root, revision string) (string, error) {
	r, err := rev(revision)
	if err != nil {
		return "", err
	}
	s, err := g.open(ctx, root, true)
	if err != nil {
		return "", err
	}
	c, err := s.resolve(ctx, r)
	if err != nil {
		return "", err
	}
	return c.text, nil
}

// Base answers the full object name of the one merge base of a and b, each a revision. None in
// common, or more than one, is a *NoBase (ErrNoBase), and no base is picked. A shallow clone is a
// *NotReady before merge-base runs, since on a cut history it answers a wrong commit.
func (g *Git) Base(ctx context.Context, root, a, b string) (string, error) {
	ra, err := rev(a)
	if err != nil {
		return "", err
	}
	rb, err := rev(b)
	if err != nil {
		return "", err
	}
	s, err := g.open(ctx, root, true)
	if err != nil {
		return "", err
	}
	if err := s.notShallow(ctx); err != nil {
		return "", err
	}
	ca, err := s.resolve(ctx, ra)
	if err != nil {
		return "", err
	}
	cb, err := s.resolve(ctx, rb)
	if err != nil {
		return "", err
	}
	out, err := s.run(ctx, verbBase(), Input{}, ca, cb)
	if silent(err) {
		return "", &NoBase{A: a, B: b}
	}
	if err != nil {
		return "", s.lacking(ctx, "git merge-base failed", err)
	}
	bases, err := parseBases(out)
	if err != nil {
		return "", &Failed{What: "git merge-base printed what it does not print", Err: err}
	}
	if len(bases) != 1 {
		return "", &NoBase{A: a, B: b, Bases: len(bases)}
	}
	return bases[0].text, nil
}

// Entries answers the regular files, the links and the submodules of the tree of the commit rev
// names, or of the index when rev is "", sorted by path. A rev that names no commit is a *Missing;
// an index that holds a path at more than one stage is a *NotReady, MergeInProgress; a root below
// the top of its work tree is a *NotReady, BelowTop, as each path would be read under a name that
// is another's. None is an empty list.
func (g *Git) Entries(ctx context.Context, root, rev string) ([]Entry, error) {
	return g.entries(ctx, root, rev, true)
}

// Files answers what Entries does but the submodules, which are not files.
func (g *Git) Files(ctx context.Context, root, rev string) ([]Entry, error) {
	return g.entries(ctx, root, rev, false)
}

// entries is Entries, with the submodules when submodules is set.
func (g *Git) entries(ctx context.Context, root, revision string, submodules bool) ([]Entry, error) {
	_, files, err := g.listing(ctx, root, revision)
	if err != nil {
		return nil, err
	}
	if !submodules {
		files = slices.DeleteFunc(files, func(e Entry) bool { return e.Submodule })
	}
	return files, nil
}

// listing is the entries of the tree rev names, or of the index for "", sorted by path, each path
// once, and the session that read them.
func (g *Git) listing(ctx context.Context, root, revision string) (*session, []Entry, error) {
	var r Value
	if revision != "" {
		var err error
		if r, err = rev(revision); err != nil {
			return nil, nil, err
		}
	}
	s, err := g.open(ctx, root, true)
	if err != nil {
		return nil, nil, err
	}
	if err := s.onTop(ctx); err != nil {
		return nil, nil, err
	}
	var files []Entry
	if revision == "" {
		files, err = s.index(ctx)
	} else {
		files, err = s.tree(ctx, r)
	}
	if err != nil {
		return nil, nil, err
	}
	slices.SortFunc(files, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	for i := 1; i < len(files); i++ {
		if files[i].Path == files[i-1].Path {
			return nil, nil, &Failed{What: "git printed one path twice", Err: fmt.Errorf("%q", clip(files[i].Path))}
		}
	}
	if files == nil {
		files = []Entry{}
	}
	return s, files, nil
}

// onTop is nil when the root is the top of its work tree, and a *NotReady, BelowTop, when git found
// the repository above it or the root is inside a git folder. The answer is git's own: the folder
// is in a work tree, and --show-prefix prints nothing there. No path git printed is compared with
// the root, so a link, a case or a short name in it cannot change the answer.
func (s *session) onTop(ctx context.Context) error {
	out, err := s.run(ctx, verbWorkTop(), Input{})
	if err != nil {
		return answer("git rev-parse --is-inside-work-tree failed", err)
	}
	if string(out) != "true\n\n" {
		return &NotReady{Reason: BelowTop}
	}
	return nil
}

// tree is the entries of the commit r names. A listing is kept by the commit's object name, which
// names one tree for good, so a second read of a commit runs no ls-tree; a rev that moved resolves
// to another commit, and so another listing.
func (s *session) tree(ctx context.Context, r Value) ([]Entry, error) {
	c, err := s.resolve(ctx, r)
	if err != nil {
		return nil, err
	}
	if files, ok := s.g.trees.get(c.text); ok {
		return slices.Clone(files), nil
	}
	out, err := s.run(ctx, verbTree(), Input{}, c)
	if err != nil {
		return nil, s.lacking(ctx, "git ls-tree failed", err)
	}
	files, err := parseTree(out)
	if err != nil {
		return nil, &Failed{What: "git ls-tree printed what it does not print", Err: err}
	}
	s.g.trees.put(c.text, slices.Clone(files))
	return files, nil
}

// index is the entries of the index at stage 0, or a *NotReady when a path is at another.
func (s *session) index(ctx context.Context) ([]Entry, error) {
	out, err := s.run(ctx, verbIndex(), Input{})
	if err != nil {
		return nil, s.lacking(ctx, "git ls-files failed", err)
	}
	files, unmerged, err := parseIndex(out)
	if err != nil {
		return nil, &Failed{What: "git ls-files printed what it does not print", Err: err}
	}
	if unmerged {
		return nil, &NotReady{Reason: MergeInProgress}
	}
	return files, nil
}

// Blob answers the whole content of the regular file at path, a path of a tree, as it is in the tree
// rev names, or in the index when rev is "". The path never enters git's argv: the file is found in
// the listing and read by its object name. A path the listing lacks, a link and a submodule are a
// *fs.PathError matching fs.ErrNotExist; a file past 4 MiB is a *Failed matching ErrPastCap before
// it is read; content of another length than the listing's is a *Failed. An empty file is an empty
// slice, never nil.
func (g *Git) Blob(ctx context.Context, root, revision, path string) ([]byte, error) {
	if err := checkTreePath(path); err != nil {
		return nil, fmt.Errorf("%w: %w", errBadPath, err)
	}
	s, files, err := g.listing(ctx, root, revision)
	if err != nil {
		return nil, err
	}
	picked, err := pick(files, []string{path})
	if err != nil {
		return nil, err
	}
	f := picked[0]
	oid, err := oidValue(f.Object)
	if err != nil {
		return nil, &Failed{What: "the listing names no object", Err: err}
	}
	out, err := s.run(ctx, verbBlob(), Input{}, oid)
	if err != nil {
		return nil, s.lacking(ctx, "git cat-file failed", err)
	}
	if int64(len(out)) != f.Size {
		return nil, &Failed{What: "git cat-file printed what it does not print",
			Err: fmt.Errorf("%q is %d bytes, and the listing says %d", clip(path), len(out), f.Size)}
	}
	return append([]byte{}, out...), nil
}

// Blobs answers the content of each of paths, in the order given, as Blob answers each alone. Every
// path is checked before anything runs, and the files are found in one listing and read by
// cat-file --batch with their object names on its stdin, one run for each 4 MiB of content. The
// first path Blob would refuse is the error, and no content comes with it. An object git says is
// missing, though the listing names it, is a *Failed and never read as empty. No path is an empty
// list.
func (g *Git) Blobs(ctx context.Context, root, revision string, paths []string) ([][]byte, error) {
	for _, p := range paths {
		if err := checkTreePath(p); err != nil {
			return nil, fmt.Errorf("%w: %w", errBadPath, err)
		}
	}
	if len(paths) == 0 {
		return [][]byte{}, nil
	}
	s, files, err := g.listing(ctx, root, revision)
	if err != nil {
		return nil, err
	}
	picked, err := pick(files, paths)
	if err != nil {
		return nil, err
	}
	out := make([][]byte, 0, len(paths))
	for len(picked) > 0 {
		n, total := 0, int64(0)
		for n < len(picked) && (n == 0 || total+picked[n].Size+blobHeader <= maxListing) {
			total += picked[n].Size + blobHeader
			n++
		}
		var names strings.Builder
		for _, f := range picked[:n] {
			names.WriteString(f.Object + "\n")
		}
		raw, err := s.run(ctx, verbBlobs(), Input{Stdin: []byte(names.String())})
		if err != nil {
			return nil, s.lacking(ctx, "git cat-file failed", err)
		}
		got, err := parseBlobs(raw, picked[:n])
		if err != nil {
			return nil, &Failed{What: "git cat-file printed what it does not print", Err: err}
		}
		out = append(out, got...)
		picked = picked[n:]
	}
	return out, nil
}

// pick finds each of paths among files, sorted by path: one absent, a link or a submodule is a
// *fs.PathError matching fs.ErrNotExist, and a file past the cap a *Failed matching ErrPastCap.
func pick(files []Entry, paths []string) ([]Entry, error) {
	picked := make([]Entry, len(paths))
	for i, p := range paths {
		at, found := slices.BinarySearchFunc(files, p, func(e Entry, p string) int { return strings.Compare(e.Path, p) })
		if !found || files[at].Link || files[at].Submodule {
			return nil, &fs.PathError{Op: "blob", Path: p, Err: fs.ErrNotExist}
		}
		if files[at].Size > maxListing {
			return nil, &Failed{What: "the file is past the cap", Err: fmt.Errorf("%w: %q is %d bytes", errPastCap, clip(p), files[at].Size)}
		}
		picked[i] = files[at]
	}
	return picked, nil
}

// Tags answers every tag, by name, with the commit it names, a tag of a tag peeled to its commit.
// None is an empty list. A tag that names no commit, or whose name TagName refuses, is a *Failed
// naming it.
func (g *Git) Tags(ctx context.Context, root string) ([]Tag, error) {
	s, err := g.open(ctx, root, true)
	if err != nil {
		return nil, err
	}
	out, err := s.run(ctx, verbTags(), Input{})
	if err != nil {
		return nil, s.lacking(ctx, "git for-each-ref failed", err)
	}
	tags, err := parseTags(out)
	if err != nil {
		return nil, &Failed{What: "git for-each-ref printed what it does not print", Err: err}
	}
	slices.SortFunc(tags, func(a, b Tag) int { return strings.Compare(a.Name, b.Name) })
	if tags == nil {
		tags = []Tag{}
	}
	return tags, nil
}

// Messages answers the message of each commit of head that base lacks, sorted by commit. base and
// head are each a full object name, never a ref name or an option, and each names a commit of the
// repository by exactly that name, or it is ErrBadRev: a name of the other hash's length, a short
// name, or a tag's object is refused. Each message is read from its commit's object as stored,
// never through git log, which re-codes it from the encoding its header names and cuts it at a
// NUL: a commit whose header names an encoding other than UTF-8, or whose message holds a NUL, is
// ErrHidden naming it. A range past the cap is a *Failed, never cut. None is an empty list.
func (g *Git) Messages(ctx context.Context, root, base, head string) ([]Message, error) {
	b, err := fullName(base)
	if err != nil {
		return nil, err
	}
	h, err := fullName(head)
	if err != nil {
		return nil, err
	}
	s, err := g.open(ctx, root, true)
	if err != nil {
		return nil, err
	}
	if err := s.notShallow(ctx); err != nil {
		return nil, err
	}
	for _, v := range []Value{b, h} {
		if err := s.isCommit(ctx, v); err != nil {
			return nil, err
		}
	}
	out, err := s.run(ctx, verbRange(), Input{}, b, h)
	if err != nil {
		return nil, s.lacking(ctx, "git rev-list failed", err)
	}
	ids, err := parseRange(out, len(b.text))
	if err != nil {
		return nil, &Failed{What: "git rev-list printed what it does not print", Err: err}
	}
	if len(ids) == 0 {
		return []Message{}, nil
	}
	var names strings.Builder
	for _, id := range ids {
		names.WriteString(id.text + "\n")
	}
	raw, err := s.run(ctx, verbCommits(), Input{Stdin: []byte(names.String())})
	if err != nil {
		return nil, s.lacking(ctx, "git cat-file failed", err)
	}
	msgs, err := parseCommits(raw, ids)
	switch {
	case errors.Is(err, errHidden):
		return nil, err
	case err != nil:
		return nil, &Failed{What: "git cat-file printed what it does not print", Err: err}
	}
	slices.SortFunc(msgs, func(x, y Message) int { return strings.Compare(x.Commit, y.Commit) })
	return msgs, nil
}

// fullName checks an end of a range: a full object name and nothing else.
func fullName(s string) (Value, error) {
	v, err := oidValue(s)
	if err != nil {
		return Value{}, fmt.Errorf("%w: an end of a range is a full object name: %w", errBadRev, err)
	}
	return v, nil
}

// isCommit is nil when c, a full object name, names a commit of the repository by that name.
func (s *session) isCommit(ctx context.Context, c Value) error {
	r, err := rev(c.text)
	if err != nil {
		return err
	}
	got, err := s.resolve(ctx, r)
	if err != nil {
		return err
	}
	if got.text != c.text {
		return fmt.Errorf("%w: %s names no commit of this repository by that name", errBadRev, c.text)
	}
	return nil
}

// Commits answers the commits reachable from to and not from from, each a revision, each commit
// with its parents and after its parents. None is an empty list. A shallow clone is a *NotReady:
// its first commits name no parent they have.
func (g *Git) Commits(ctx context.Context, root, from, to string) ([]Commit, error) {
	rf, err := rev(from)
	if err != nil {
		return nil, err
	}
	rt, err := rev(to)
	if err != nil {
		return nil, err
	}
	s, err := g.open(ctx, root, true)
	if err != nil {
		return nil, err
	}
	if err := s.notShallow(ctx); err != nil {
		return nil, err
	}
	cf, err := s.resolve(ctx, rf)
	if err != nil {
		return nil, err
	}
	ct, err := s.resolve(ctx, rt)
	if err != nil {
		return nil, err
	}
	out, err := s.run(ctx, verbCommitsBetween(), Input{}, ct, cf)
	if err != nil {
		return nil, s.lacking(ctx, "git rev-list failed", err)
	}
	commits, err := parseParents(out)
	if err != nil {
		return nil, &Failed{What: "git rev-list printed what it does not print", Err: err}
	}
	return commits, nil
}
