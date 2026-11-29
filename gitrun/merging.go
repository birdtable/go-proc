package gitrun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/birdtable/go-files/confine"
)

// maxMergeHead is the cap of the MERGE_HEAD file: an object name a line, as many as an octopus
// merge brings in.
const maxMergeHead = 64 << 10

// Merging answers the commits the merge in progress in root's worktree brings in, from the
// MERGE_HEAD file git writes when a merge stops before its commit, and none, an empty list, when
// there is no such file. It reads the file itself, where git says the worktree keeps it, never a
// rev named MERGE_HEAD: with no file, rev-parse falls through to a tag or a branch of that name,
// and that is no merge. The file is read through a root at its folder, as a regular file of at
// most 64 KiB reached through no link at its name (go-files' confine.ReadCapped). Each line names a
// commit of the repository by that name, or the answer is a *Failed.
func (g *Git) Merging(ctx context.Context, root string) ([]string, error) {
	s, err := g.open(ctx, root, true)
	if err != nil {
		return nil, err
	}
	out, err := s.run(ctx, verbMergeHead(), Input{})
	if err != nil {
		return nil, answer("git rev-parse --git-path failed", err)
	}
	where, ok := bytes.CutSuffix(out, []byte{'\n'})
	// relative to the root for the main worktree, absolute for a linked one; git for Windows
	// prints forward slashes
	p := filepath.FromSlash(string(where))
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	if !ok || len(where) == 0 || bytes.ContainsAny(where, "\n\r\x00") || filepath.Base(p) != "MERGE_HEAD" {
		return nil, &Failed{What: "git rev-parse --git-path printed what it does not print", Err: fmt.Errorf("%q", clip(string(out)))}
	}
	data, err := readMergeHead(p)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, &Failed{What: "the MERGE_HEAD file could not be read", Err: err}
	}
	heads, err := parseMergeHead(data)
	if err != nil {
		return nil, &Failed{What: "the MERGE_HEAD file holds what git does not write", Err: err}
	}
	for _, h := range heads {
		r, err := rev(h)
		if err != nil {
			return nil, &Failed{What: "the MERGE_HEAD file holds what git does not write", Err: err}
		}
		c, err := s.resolve(ctx, r)
		if errors.Is(err, errNoRev) {
			return nil, &Failed{What: "the MERGE_HEAD file names what is not a commit", Err: err}
		}
		if err != nil {
			return nil, err
		}
		if c.text != h {
			return nil, &Failed{What: "the MERGE_HEAD file names what is not a commit", Err: fmt.Errorf("%s peels to %s", h, c.text)}
		}
	}
	return heads, nil
}

// readMergeHead reads the file at p, a regular file no larger than the cap, through a root at its
// folder, so no link at its name is followed.
func readMergeHead(p string) (_ []byte, err error) {
	r, err := os.OpenRoot(filepath.Dir(p))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, r.Close()) }()
	return confine.ReadCapped(r, filepath.Base(p), maxMergeHead)
}

// WorkObjects answers the object name git would give each of paths, a file of the work tree at
// root named as Files names it, if its bytes were staged as they are, in the order given: one run
// of hash-object --no-filters --stdin-paths, with no -w, over the paths that are regular files. No
// attribute is read for a path, so no end-of-line conversion and no clean program the repository
// names runs, and nothing is written: a file git would filter answers the name of its bytes, not of
// what git add would store.
//
// A path is handed to git only when go-files' confine.NoLinks finds a regular file there, reached
// through no link from root, and the path does not begin with a double quote, which --stdin-paths
// would unquote; any other path answers "": one that is absent, a link, a folder or another kind of
// file, one below a link, and one checkTreePath refuses. A path that changes between the look and
// git's read is hashed as git finds it; that gap is the caller's, as for any read of a tree someone
// edits meanwhile.
//
// hash-object is off the read list, so the run is a Writes verb's, with an empty hooks folder
// WorkObjects makes for it and removes after. No path is an empty list, and nothing runs. A root
// that cannot be opened, a run that fails, or output that is not one object name a line for each
// path handed to git, is an error, and no name is answered with it.
func (g *Git) WorkObjects(ctx context.Context, root string, paths []string) ([]string, error) {
	if err := checkPath(root); err != nil {
		return nil, fmt.Errorf("the root: %w", err)
	}
	out := make([]string, len(paths))
	if len(paths) == 0 {
		return out, nil
	}
	sent, err := regularFiles(root, paths)
	if err != nil {
		return nil, &Failed{What: "the work tree could not be opened", Err: err}
	}
	if len(sent) == 0 {
		return out, nil
	}
	s, err := g.open(ctx, root, false)
	if err != nil {
		return nil, err
	}
	var names strings.Builder
	for _, i := range sent {
		names.WriteString(paths[i] + "\n")
	}
	raw, err := s.withHooks(ctx, verbWork(), Input{Stdin: []byte(names.String())})
	if err != nil {
		return nil, answer("git hash-object failed", err)
	}
	ids, err := parseWork(raw, len(sent))
	if err != nil {
		return nil, &Failed{What: "git hash-object printed what it does not print", Err: err}
	}
	for k, i := range sent {
		out[i] = ids[k].text
	}
	return out, nil
}

// withHooks runs v, a Writes verb of gitrun's own, with in and an empty hooks folder made for this
// run alone, readable by this account alone, and removed after it.
func (s *session) withHooks(ctx context.Context, v Verb, in Input) (_ []byte, err error) {
	dir, err := os.MkdirTemp("", "gitrun-hooks-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.Remove(dir)) }()
	hooks, err := Path().Value(dir)
	if err != nil {
		return nil, err
	}
	in.Hooks = hooks
	return s.run(ctx, v, in)
}

// regularFiles answers the index in paths of each that is a regular file under dir, reached
// through no link, and a path --stdin-paths reads as it is: one checkTreePath takes, not beginning
// with a double quote. A path NoLinks refuses or finds missing is left out; only a dir that cannot
// be opened is an error.
func regularFiles(dir string, paths []string) (_ []int, err error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, r.Close()) }()
	var sent []int
	for i, p := range paths {
		if checkTreePath(p) != nil || strings.HasPrefix(p, `"`) {
			continue
		}
		name, err := confine.Local(p)
		if err != nil {
			continue
		}
		fi, err := confine.NoLinks(r, name)
		if err != nil || fi == nil || !fi.Mode().IsRegular() {
			continue
		}
		sent = append(sent, i)
	}
	return sent, nil
}
