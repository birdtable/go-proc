package gitrun

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

// band is what a git's version allows a verb that reads objects.
type band int

const (
	// bandOld is a git before 2.38, which has no ls-files --format: no verb that reads objects runs.
	bandOld band = iota + 1
	// bandPartial is a git from 2.38 to 2.43, which has no --no-lazy-fetch: a verb that reads
	// objects runs only in a repository that names no promisor remote.
	bandPartial
	// bandNoLazy is a git from 2.44 on: every verb that reads objects runs with --no-lazy-fetch.
	bandNoLazy
)

// version is a git's version as it prints it.
type version struct {
	major, minor, patch int
	text                string
}

func (v version) atLeast(major, minor int) bool {
	return v.major > major || v.major == major && v.minor >= minor
}

// bandOf is the band of v.
func bandOf(v version) band {
	switch {
	case !v.atLeast(2, 38):
		return bandOld
	case !v.atLeast(2, 44):
		return bandPartial
	}
	return bandNoLazy
}

// versionLine is the whole of what `git version` prints: three numbers, none with a leading zero,
// and only the suffixes of a release candidate, a Windows build or Apple's.
var versionLine = regexp.MustCompile(`^git version (0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})((?:\.rc[0-9]{1,3})?(?:\.windows\.[0-9]{1,4})?(?: \(Apple Git-[0-9]{1,6}\))?)\n$`)

// parseVersion reads what `git version` prints, strictly: anything else is an error.
func parseVersion(out []byte) (version, error) {
	m := versionLine.FindSubmatch(out)
	if m == nil {
		return version{}, fmt.Errorf("git version printed %q, which is no version", clip(string(out)))
	}
	var n [3]int
	for i := range n {
		v, err := strconv.Atoi(string(m[i+1]))
		if err != nil {
			return version{}, err
		}
		n[i] = v
	}
	return version{major: n[0], minor: n[1], patch: n[2], text: fmt.Sprintf("%d.%d.%d%s", n[0], n[1], n[2], m[4])}, nil
}

// Ready is nil when a verb that reads objects may run in root, an absolute, clean path of this
// system: not on a git before 2.38 (a *NotReady, TooOld), and on one before 2.44 not in a
// repository whose configuration or the account's names a promisor remote, since such a git would
// fetch a missing object from it (a *NotReady, PartialClone). Ready reads root as a verb without
// Bare does, so a bare repository's configuration is not read there; Run's own check for a Bare
// verb reads it with GIT_DIR at the folder, and answers PartialClone for a promisor it names. The version is read once for each
// path the Git starts. A run that fails is a *Failed; a WithCheck error is answered as it is.
func (g *Git) Ready(ctx context.Context, root string) error {
	if err := checkPath(root); err != nil {
		return fmt.Errorf("the root: %w", err)
	}
	path, err := g.program(ctx)
	if err != nil {
		return err
	}
	_, err = g.ready(ctx, path, root, false)
	return err
}

// hooksOff is nil when the git at path runs no hook a configuration names under a Writes verb's
// pins: any git but 2.54, which runs them beside the hooks folder and reads no
// hook.<event>.enabled. Before 2.54 git has no such hooks; from 2.55 hook.<event>.enabled=false
// holds each event's off.
func (g *Git) hooksOff(ctx context.Context, path, dir string) error {
	v, err := g.version(ctx, path, dir)
	if err != nil {
		return err
	}
	if v.major == 2 && v.minor == 54 {
		return &NotReady{Reason: HookConfig, Found: v.text}
	}
	return nil
}

// ready is the band of the git at path, when it allows a verb that reads objects in dir; bare is
// the verb's Bare, which the promisor read takes, so it reads a bare repository's configuration.
func (g *Git) ready(ctx context.Context, path, dir string, bare bool) (band, error) {
	v, err := g.version(ctx, path, dir)
	if err != nil {
		return 0, err
	}
	switch b := bandOf(v); b {
	case bandOld:
		return b, &NotReady{Reason: TooOld, Found: v.text}
	case bandPartial:
		return b, g.noPromisor(ctx, path, dir, v, bare)
	case bandNoLazy:
		// --no-lazy-fetch holds a promisor off, so the configuration is not read.
	}
	return bandNoLazy, nil
}

// version is the version of the git at path, read once for the path last read. Two runs that find
// it unread may both read it; each reads the same.
func (g *Git) version(ctx context.Context, path, dir string) (version, error) {
	g.mu.Lock()
	known, v := g.bandPath == path, g.found
	g.mu.Unlock()
	if known {
		return v, nil
	}
	out, err := g.own(ctx, path, dir, verbVersion())
	if err != nil {
		return version{}, &Failed{What: "git version could not be read", Err: err}
	}
	v, err = parseVersion(out)
	if err != nil {
		return version{}, &Failed{What: "git version printed what it does not print", Err: err}
	}
	g.mu.Lock()
	g.bandPath, g.found = path, v
	g.mu.Unlock()
	return v, nil
}

// noPromisor is nil when the repository's configuration and the account's name no promisor remote,
// read with GIT_DIR at dir when bare:
// neither extensions.partialclone, nor any remote.<name>.promisor or remote.<name>.partialclonefilter
// (git takes a remote with a filter for a promisor), whatever its value. git config exits 1, saying
// nothing, when no key matches.
func (g *Git) noPromisor(ctx context.Context, path, dir string, v version, bare bool) error {
	read := verbPromisor()
	read.Bare = bare
	out, err := g.own(ctx, path, dir, read)
	if ex, ok := errors.AsType[*Exited](err); ok && ex.Code == 1 && len(ex.Stderr) == 0 {
		return nil
	}
	if err != nil {
		return &Failed{What: "git config could not be read", Err: err}
	}
	if len(out) == 0 {
		return &Failed{What: "git config matched and printed nothing", Err: errors.New("an empty answer with exit 0")}
	}
	return &NotReady{Reason: PartialClone, Found: v.text}
}

// verbVersion reads git's version.
func verbVersion() Verb {
	return Verb{Name: "version", Args: words("version"), Max: maxStdout}
}

// verbPromisor reads whether the repository fetches a missing object from a promisor remote,
// NUL-separated (-z), so a value holds no line that reads as another key.
func verbPromisor() Verb {
	return Verb{
		Name: "config-promisor",
		Args: words("config", "-z", "--get-regexp", `^(extensions\.partialclone|remote\..+\.(promisor|partialclonefilter))$`),
		Max:  maxStdout,
	}
}
