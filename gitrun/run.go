package gitrun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/birdtable/go-proc/gitenv"
	"github.com/birdtable/go-proc/proc"
)

// Run runs v in dir, an absolute, clean path of this system, with each slot of v filled, in order,
// by vals, and in handed to it, and answers what git printed on stdout.
//
// Before anything starts it refuses a Verb that breaks a rule Verb names (ErrUnknownVerb), a dir
// that is no Path (ErrBadPath), an Input the verb does not take or values that do not fit its slots
// (ErrSlots), and a value its slot does not take (ErrValue); a WithCheck error is answered as the
// check gave it. An Objects verb runs only once Ready is nil in dir, and answers Ready's error
// otherwise. A Writes verb on git 2.54 or later whose configuration, read as its run reads it,
// names any hook.<name>.command or hook.<name>.event is a *NotReady, HookConfig, and starts
// nothing: that git runs such a hook beside the hooks folder, and no -c takes a command back.
//
// The run is git at the checked path, with a Transports verb's resets (argv says them), v's -c
// pairs, then the prefix (--no-replace-objects, core.commitGraph=false, --no-optional-locks,
// core.fsmonitor=false, advice.graftFileDeprecated=false, protocol.allow=never,
// safe.bareRepository=explicit, gc.auto=0, maintenance.auto=false, and the editor, signature and
// alternate-refs programs the null device), --no-lazy-fetch first for an
// Objects verb on git 2.44 or later, and, for a Writes verb, core.hooksPath at Input.Hooks and
// every hook event off, before the rest of v, with --upload-pack=git-upload-pack after a Transports
// verb's fetch. Its environment is gitenv.Env of the system's part alone
// (proc.SystemEnv), with GIT_GRAFT_FILE the null device, LC_ALL=C, GIT_ALLOW_PROTOCOL v.Transports
// or none, GIT_NO_LAZY_FETCH=1, GIT_EDITOR and GIT_SEQUENCE_EDITOR the null device, a Transports
// verb's prompt and proxy pins, the home, the index, a Bare verb's GIT_DIR (dir), and Input.Env.
// It runs in a process tree of its own, killed whole at its end.
//
// A run that ends at its deadline is ErrDeadline, one that prints past v.Max on stdout or past 4 KiB
// on stderr ErrPastCap, one whose output a process outside its tree still held ErrEscaped, and one
// that exits with a code other than 0 an *Exited. A cancelled ctx is ctx's error.
func (g *Git) Run(ctx context.Context, dir string, v Verb, in Input, vals ...Value) ([]byte, error) {
	if err := held(v); err != nil {
		return nil, err
	}
	if err := checkPath(dir); err != nil {
		return nil, fmt.Errorf("the folder: %w", err)
	}
	if err := fits(v, in); err != nil {
		return nil, err
	}
	rest, err := fill(v, vals)
	if err != nil {
		return nil, err
	}
	path, err := g.program(ctx)
	if err != nil {
		return nil, err
	}
	noLazy := false
	if v.Objects {
		b, err := g.ready(ctx, path, dir, v.Bare)
		if err != nil {
			return nil, err
		}
		noLazy = b == bandNoLazy
	}
	return g.start(ctx, path, dir, v, in, argv(v, in, rest, noLazy))
}

// own runs one of gitrun's own verbs, which take no value, no input and read no object, at path,
// held to Verb's rules as a caller's verb is.
func (g *Git) own(ctx context.Context, path, dir string, v Verb) ([]byte, error) {
	if err := held(v); err != nil {
		return nil, err
	}
	rest, err := fill(v, nil)
	if err != nil {
		return nil, err
	}
	return g.start(ctx, path, dir, v, Input{}, argv(v, Input{}, rest, false))
}

// argv is every argument of a run of v after git's path: a Transports verb's resets, then v's -c
// pairs, then the prefix, after them so that no pair sets a key the
// prefix pins (git takes the last value a -c gives a key), then a Writes verb's hooks pins, then the
// subcommand, --upload-pack=git-upload-pack for a Transports verb, and the rest of rest, v's filled
// arguments.
//
// A Writes verb's hooks pins are core.hooksPath at Input.Hooks and hook.<event>.enabled=false
// for each of hookEvents, which git 2.55 and later read as an event's switch, a second guard
// behind hooksOff's read: an event whose name a configuration also gives a hook of its own is no
// event's switch to git, and an older git ignores the key it does not know.
//
// The resets come first so that a caller's own credential.helper or core.sshCommand follows them:
// credential.helper= empties git's list of helpers, core.sshCommand=ssh and core.askPass the null
// device stand over the repository's. --upload-pack is fetch's own option because a -c of
// remote.<name>.uploadpack would not win: git takes the first uploadpack it is given, the
// repository's.
func argv(v Verb, in Input, rest []string, noLazy bool) []string {
	var hooks, resets, pack []string
	if v.Writes {
		hooks = []string{"-c", "core.hooksPath=" + in.Hooks.text}
		for _, e := range hookEvents() {
			hooks = append(hooks, "-c", "hook."+e+".enabled=false")
		}
	}
	if len(v.Transports) > 0 {
		resets = []string{"-c", "credential.helper=", "-c", "core.sshCommand=ssh", "-c", "core.askPass=" + os.DevNull}
		pack = []string{"--upload-pack=git-upload-pack"}
	}
	i, _ := configPairs(v.Args, len(v.Transports) > 0)
	return slices.Concat(resets, rest[:i], prefix(noLazy), hooks, rest[i:i+1], pack, rest[i+1:])
}

// hookEvents is every hook event githooks(5) names for git 2.56.
func hookEvents() []string {
	return []string{
		"applypatch-msg", "pre-applypatch", "post-applypatch", "pre-commit", "pre-merge-commit",
		"prepare-commit-msg", "commit-msg", "post-commit", "pre-rebase", "post-checkout", "post-merge",
		"pre-push", "pre-receive", "update", "proc-receive", "post-receive", "post-update",
		"reference-transaction", "push-to-checkout", "pre-auto-gc", "post-rewrite", "sendemail-validate",
		"fsmonitor-watchman", "p4-changelist", "p4-prepare-changelist", "p4-post-changelist",
		"p4-pre-submit", "post-index-change",
	}
}

// start is the one place git is started: through proc.Run, with args (argv's), the environment,
// the verb's cap and the deadline, once a Writes verb's git is shown to run no hook a configuration
// names (hooksOff), but for gitrun's own noHook verb. The observer sees every run handed to proc.Run.
func (g *Git) start(ctx context.Context, path, dir string, v Verb, in Input, args []string) ([]byte, error) {
	if v.Writes && !v.noHook {
		if err := g.hooksOff(ctx, path, dir, v, in); err != nil {
			return nil, err
		}
	}
	wait := g.wait
	if v.Long {
		wait *= 12
	}
	env, err := g.env(v, in, dir)
	if err != nil {
		return nil, err
	}
	c := proc.Cmd{Path: path, Args: args, Dir: dir, Env: env, Timeout: wait, MaxOutput: v.Max, Drain: drain}
	if v.Stdin {
		c.Stdin = bytes.NewReader(in.Stdin)
	}
	res, err := proc.Run(ctx, c)
	g.observe(Ran{Verb: v.Name, Argv: append([]string{path}, args...), Env: env, Dir: dir, Code: res.Code})
	return result(ctx, wait, res, err)
}

// prefix is what every run puts before its verb, after the verb's own -c pairs:
//   - replace refs never swap one object for another;
//   - the commit-graph file, whose parent lists git trusts over the objects', is never read;
//   - a read takes no optional lock;
//   - the repository's fsmonitor program is not started;
//   - the advice git prints for the graft file, which it opens even empty, is kept off stderr;
//   - no transport is taken by the configuration's leave (protocol.allow=never under the env's
//     GIT_ALLOW_PROTOCOL, which git reads first);
//   - a bare repository is read only where GIT_DIR or --git-dir names it, never one git finds in
//     the folder a run starts in (safe.bareRepository=explicit), so a tree that holds a bare
//     repository's files, a vendored one or a test's, never has its config read;
//   - no write ends in auto maintenance (gc.auto=0, maintenance.auto=false), which would run the
//     programs the repository's gc.recentObjectsHook names: that key takes several values, so no
//     pin stands over them, and no Verb may set either key;
//   - the editor and the signature programs are the null device, which runs nothing, so no edit
//     waits on a terminal and no signature is made or checked by a program the configuration names;
//     so is the program rev-list --alternate-refs, or the line on its --stdin, and a fetch's
//     negotiation, run through the shell to list an alternate's refs.
//
// --no-lazy-fetch, first for an Objects verb on git 2.44 or later, says again what the env's
// GIT_NO_LAZY_FETCH says for every run.
func prefix(noLazy bool) []string {
	p := []string{
		"--no-replace-objects", "-c", "core.commitGraph=false", "--no-optional-locks",
		"-c", "core.fsmonitor=false", "-c", "advice.graftFileDeprecated=false",
		"-c", "protocol.allow=never", "-c", "safe.bareRepository=explicit",
		"-c", "gc.auto=0", "-c", "maintenance.auto=false",
	}
	for _, key := range nullPrograms() {
		p = append(p, "-c", key+"="+os.DevNull)
	}
	if noLazy {
		p = append([]string{"--no-lazy-fetch"}, p...)
	}
	return p
}

// nullPrograms is the configuration naming a program that edits, makes or checks a signature, or
// lists an alternate's refs, which every run pins to the null device. Each takes one value, the
// last given, so the pin stands over the repository's. docs/gitrun.md lists every key of git
// 2.56.0's configuration whose value git runs, and what holds each.
func nullPrograms() []string {
	return []string{
		"core.editor", "sequence.editor", "gpg.program", "gpg.openpgp.program", "gpg.x509.program",
		"gpg.ssh.program", "gpg.ssh.defaultKeyCommand", "core.alternateRefsCommand",
	}
}

// noTransport is a GIT_ALLOW_PROTOCOL that names no transport: no URL's scheme and no remote
// helper's name starts with -.
const noTransport = "-"

// env is a run's whole environment: gitenv.Env over the system's part alone, so nothing of this
// process's reaches git, a hook's GIT_DIR or a GIT_CONFIG_ override among it. GIT_GRAFT_FILE names
// the null device, so a repository's info/grafts never gives a commit other parents. The home is
// WithHome's, or none; a run handed Input.Home, a NoHome verb's or a Writes verb's, has
// gitenv.NoHome of it, and a NoAccount verb that keeps its home reads no global configuration (gitenv.NoGlobalConfig, after Env, as gitenv says).
//
// GIT_ALLOW_PROTOCOL is Transports, or noTransport, and git puts it over every protocol.* key, so
// no lazy fetch, remote helper, or remote-object-info reaches a remote the verb does not name;
// GIT_NO_LAZY_FETCH holds a lazy fetch off on git 2.44 or later besides. GIT_EDITOR and
// GIT_SEQUENCE_EDITOR, which git reads over core.editor and the caller's EDITOR and VISUAL, are
// the null device. A Transports verb also has GIT_ASKPASS and SSH_ASKPASS, which git reads over
// core.askPass, the null device, and gitenv's GIT_TERMINAL_PROMPT=0, so a prompt runs nothing; and
// GIT_PROXY_COMMAND empty, which git reads first and then takes no core.gitProxy (a -c would lose).
// A Bare verb's GIT_DIR is dir, the folder the run starts in.
func (g *Git) env(v Verb, in Input, dir string) ([]string, error) {
	allow := noTransport
	if len(v.Transports) > 0 {
		allow = strings.Join(v.Transports, ":")
	}
	add := []string{
		"GIT_GRAFT_FILE=" + os.DevNull, "LC_ALL=C", "GIT_ALLOW_PROTOCOL=" + allow, "GIT_NO_LAZY_FETCH=1",
		"GIT_EDITOR=" + os.DevNull, "GIT_SEQUENCE_EDITOR=" + os.DevNull,
	}
	if len(v.Transports) > 0 {
		add = append(add, "GIT_ASKPASS="+os.DevNull, "SSH_ASKPASS="+os.DevNull, "GIT_PROXY_COMMAND=")
	}
	if v.NoHome || in.Home != (Value{}) {
		home, err := gitenv.NoHome(in.Home.text)
		if err != nil {
			return nil, fmt.Errorf("%w: the run's home: %w", errBadPath, err)
		}
		add = append(add, home...)
	} else {
		add = append(add, g.home...)
	}
	if v.Index {
		add = append(add, "GIT_INDEX_FILE="+in.Index.text)
	}
	if v.Bare {
		add = append(add, "GIT_DIR="+dir)
	}
	env := gitenv.Env(proc.SystemEnv(), append(add, in.Env...)...)
	if v.NoAccount && !v.NoHome && in.Home == (Value{}) {
		env = append(env, gitenv.NoGlobalConfig()...)
	}
	return env, nil
}

// result is what a run that ended with err answers: an ended context, the deadline, output past a
// cap, a process outside the tree that held the output, git's own exit, or its output.
func result(ctx context.Context, wait time.Duration, res proc.Result, err error) ([]byte, error) {
	ended := func(why string) bool { return errors.Is(err, proc.Ended{Why: why}) }
	switch {
	case ended(proc.WhyCancelled) && ctx.Err() != nil:
		return nil, ctx.Err()
	case ended(proc.WhyDeadline):
		return nil, fmt.Errorf("%w (%s)", errDeadline, wait)
	case ended(proc.WhyCap) || len(res.Stderr) > maxStderr:
		return nil, errPastCap
	case ended(proc.WhyEscaped):
		return nil, fmt.Errorf("%w: %w", errEscaped, err)
	}
	// proc gives a program's own exit as Code and no error; a death by a signal not the run's stays
	// an error, answered as it is.
	if err != nil {
		return nil, err
	}
	if res.Code != 0 {
		return nil, &Exited{Code: res.Code, Stderr: res.Stderr}
	}
	return res.Stdout, nil
}
