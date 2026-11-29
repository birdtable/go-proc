// Package gitrun runs git, and every verb it runs is held to the same rules: the binary at a path
// the caller gives, never one found on PATH; a fixed prefix that no verb can take back; a bare
// environment; a cap on what it prints and a deadline; and a process tree of its own, through
// go-proc's proc.Run, killed whole when the run ends.
//
// A verb is a Verb: fixed words and typed slots. A caller's text enters an argv only as a Value of a
// slot's Kind, checked when it is made and again at the slot. Run refuses, before anything starts, a
// Verb that would undo what gitrun pins: a word before git's subcommand other than -c key=value, a
// -c on a key gitrun sets, an option that moves the repository, git's own folder or its
// configuration, a subcommand outside the list Verb names, and an environment name that would undo
// the bare environment.
//
// A Git is safe for concurrent use.
package gitrun

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/birdtable/go-proc/gitenv"
)

// Git runs git at one path. Make it with New.
type Git struct {
	path  string
	check func(ctx context.Context, path string) (string, error)
	// home is the add of gitenv.Home of WithHome's folder, nil without one.
	home  []string
	wait  time.Duration
	onRun func(Ran)

	// mu guards the band: the path whose version was read, and what it read.
	mu       sync.Mutex
	bandPath string
	found    version

	// trees is the listings of the commits last read, by the commit's object name, each a
	// commit's whole tree with its submodules. It locks itself.
	trees *cache[[]Entry]
}

// Option sets a Git up. New refuses one whose value is out of its range.
type Option func(*options)

type options struct {
	check    func(ctx context.Context, path string) (string, error)
	checkSet bool
	home     string
	homeSet  bool
	wait     time.Duration
	onRun    func(Ran)
}

// WithCheck has f called before every run with the path New was given, and the path f answers is
// the one started, held to New's rules for a path again. An error f answers is the run's, as f gave
// it, and nothing starts. New refuses a nil f.
func WithCheck(f func(ctx context.Context, path string) (string, error)) Option {
	return func(o *options) { o.check, o.checkSet = f, true }
}

// WithHome hands every run dir as its home (gitenv.Home), so git reads the account's own
// configuration there, but for a verb with NoAccount or NoHome. dir is a path of this system: New
// refuses one that is not absolute and clean, or holds a control character. Without WithHome no
// run is handed a home at all.
func WithHome(dir string) Option {
	return func(o *options) { o.home, o.homeSet = dir, true }
}

// WithDeadline shortens the deadline of every run, 10 seconds without it, to d; a Long verb's is
// twelve times d. New refuses a d that is not above 0 and at most 10 seconds.
func WithDeadline(d time.Duration) Option {
	return func(o *options) { o.wait = d }
}

// WithOnRun has f called after each run gitrun hands to proc.Run, once proc.Run has returned, with
// a record of it that is f's own: nothing f does to it reaches gitrun. A run refused before that is
// not seen. The record holds the run's whole environment,
// Input.Env as the caller gave it among it, so a caller that hands a secret there sees it in its own
// observer; gitrun adds no secret of its own. f is called on the goroutine that ran git, and a run
// returns only once f has.
func WithOnRun(f func(Ran)) Option {
	return func(o *options) { o.onRun = f }
}

// Ran is the record of one run: the verb's name, the argv as it was started (the path first), its
// whole environment, the folder, and the exit code, -1 when it did not exit.
type Ran struct {
	Verb string
	Argv []string
	Env  []string
	Dir  string
	Code int
}

// The bounds of every run. A run past its deadline is ended and fails; one that prints past its cap
// fails, and what it printed is never cut and read as if it were whole.
const (
	deadline  = 10 * time.Second
	maxStdout = 64 << 10
	maxStderr = 4 << 10
	// maxListing is the cap of a verb that prints a tree, the index, the tags or a file's content.
	maxListing = 4 << 20
	// blobHeader is the room a batch read of objects gives the header of each, past its content.
	blobHeader = 96
	// drain is how long a run reads a pipe that a process which left its tree still holds, once
	// the tree is killed (proc.Cmd.Drain).
	drain = 10 * time.Second
)

// New makes a Git that runs the program at path. It starts nothing and reads no file: a git that is
// missing is found when it is first run. path is absolute and clean on this system, UTF-8, and holds
// no control character and no =, which a launcher reads as a setting; anything else is ErrProgram.
// PATH is never searched.
func New(path string, opts ...Option) (*Git, error) {
	if err := checkProgram(path); err != nil {
		return nil, err
	}
	o := options{wait: deadline}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	g := &Git{path: path, check: o.check, wait: o.wait, onRun: o.onRun, trees: newCache[[]Entry](maxTrees)}
	if o.checkSet && o.check == nil {
		return nil, fmt.Errorf("%w: WithCheck was given no function", errValue)
	}
	if o.wait <= 0 || o.wait > deadline {
		return nil, fmt.Errorf("%w: the deadline %s is not above 0 and at most %s", errValue, o.wait, deadline)
	}
	if o.homeSet {
		if err := checkPath(o.home); err != nil {
			return nil, fmt.Errorf("the home folder: %w", err)
		}
		home, err := gitenv.Home(o.home)
		if err != nil {
			return nil, fmt.Errorf("%w: the home folder: %w", errBadPath, err)
		}
		g.home = home
	}
	return g, nil
}

// checkProgram is nil for a path git may be started at.
func checkProgram(path string) error {
	if path == "" || !utf8.ValidString(path) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("%w: %q is not an absolute, clean path", errProgram, clip(path))
	}
	if strings.ContainsFunc(path, unicode.IsControl) || strings.ContainsRune(path, '=') {
		return fmt.Errorf("%w: %q holds a control character or an =", errProgram, clip(path))
	}
	return nil
}

// program is the path this run starts: the check's answer, or New's path without one.
func (g *Git) program(ctx context.Context) (string, error) {
	path := g.path
	if g.check != nil {
		p, err := g.check(ctx, path)
		if err != nil {
			return "", err
		}
		path = p
	}
	if err := checkProgram(path); err != nil {
		return "", fmt.Errorf("the check answered: %w", err)
	}
	return path, nil
}

// observe hands the observer its own copy of r.
func (g *Git) observe(r Ran) {
	if g.onRun == nil {
		return
	}
	r.Argv, r.Env = slices.Clone(r.Argv), slices.Clone(r.Env)
	g.onRun(r)
}
