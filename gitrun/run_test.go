package gitrun

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-testkit/fake"

	"github.com/birdtable/go-proc/gitenv"
	"github.com/birdtable/go-proc/gitenv/gittest"
)

// TestAHungGitEndsAtTheDeadline: a git that never ends is ended at the deadline, ErrDeadline, and
// the observer sees it with no exit code. The git writes a mark, then hangs. A deadline that came
// before the mark says only that the machine was slow to start the program, so it is tried again
// with twice the wait, and the assertions are made on the first run that reached its mark.
//
// What it costs when this fails: a git waiting on a lock or a remote holds its caller for ever.
func TestAHungGitEndsAtTheDeadline(t *testing.T) {
	t.Parallel()
	for wait := 200 * time.Millisecond; ; wait *= 2 {
		if wait > deadline {
			t.Fatalf("the git never reached its mark, even given %s", wait/2)
		}
		mark := filepath.Join(t.TempDir(), "mark")
		r := &runs{}
		g := newGit(t, standIn(t, fake.WriteFile(mark, "x"), fake.Sleep(time.Minute)), r, WithDeadline(wait))
		_, err := g.Run(t.Context(), t.TempDir(), revParse(), Input{}, value(t, Rev(), "main"))
		if _, statErr := os.Stat(mark); statErr != nil {
			continue
		}
		if !errors.Is(err, ErrDeadline) {
			t.Fatalf("a hung git: %v, want ErrDeadline", err)
		}
		if got := r.list(); len(got) != 1 || got[0].Code != -1 {
			t.Errorf("the hung run was seen as %v, want one run with code -1", got)
		}
		return
	}
}

// TestAGitThatPrintsPastItsCapFails: stdout past the verb's cap, and stderr past 4 KiB, are
// ErrPastCap, never what it printed cut short.
//
// What it costs when this fails: a listing cut at the cap is read as the whole tree, and a file
// past it is taken as missing.
func TestAGitThatPrintsPastItsCapFails(t *testing.T) {
	t.Parallel()
	small := revParse()
	small.Max = 1024
	g := newGit(t, standIn(t, fake.Flood("0123456789abcdef")), &runs{})
	if out, err := g.Run(t.Context(), t.TempDir(), small, Input{}, value(t, Rev(), "main")); !errors.Is(err, ErrPastCap) || out != nil {
		t.Errorf("stdout past the cap: %d bytes, %v, want ErrPastCap and nothing", len(out), err)
	}
	g = newGit(t, standIn(t, fake.Err(strings.Repeat("e", maxStderr+1)), fake.Exit(1)), &runs{})
	if _, err := g.Run(t.Context(), t.TempDir(), revParse(), Input{}, value(t, Rev(), "main")); !errors.Is(err, ErrPastCap) {
		t.Errorf("stderr past 4 KiB: %v, want ErrPastCap", err)
	}
	g = newGit(t, standIn(t, fake.Out(strings.Repeat("o", 1024))), &runs{})
	if out, err := g.Run(t.Context(), t.TempDir(), small, Input{}, value(t, Rev(), "main")); err != nil || len(out) != 1024 {
		t.Errorf("stdout at the cap: %d bytes, %v, want all 1024", len(out), err)
	}
}

// TestAnExitIsExitedWithGitsWordsQuoted: an exit other than 0 is an *Exited with the code and
// stderr, and its text quotes stderr, so no control sequence of git's reaches a log raw.
//
// What it costs when this fails: a repository's name or a remote's answer writes escape sequences
// into the caller's terminal or log.
func TestAnExitIsExitedWithGitsWordsQuoted(t *testing.T) {
	t.Parallel()
	words := "fatal: \x1b[31mred\x1b[0m\n"
	g := newGit(t, standIn(t, fake.Out("half"), fake.Err(words), fake.Exit(128)), &runs{})
	out, err := g.Run(t.Context(), t.TempDir(), revParse(), Input{}, value(t, Rev(), "main"))
	ex, ok := errors.AsType[*Exited](err)
	if !ok || ex.Code != 128 || string(ex.Stderr) != words || out != nil {
		t.Fatalf("an exit of 128: %q, %v, want an *Exited of 128 with stderr and no output", out, err)
	}
	if s := err.Error(); strings.ContainsRune(s, '\x1b') || !strings.Contains(s, `"fatal: \x1b[31mred\x1b[0m"`) {
		t.Errorf("the error carries git's words as %q, want them quoted", s)
	}
}

// TestTheArgvIsThePrefixThenTheVerb: every run is git at its path with the verb's -c pairs, then
// the fixed prefix, then the rest of the verb's words with each slot filled; a Writes verb takes
// core.hooksPath at Input.Hooks and hook.<event>.enabled=false for every event githooks(5) names
// after the prefix, and an Objects verb on 2.44 or later
// --no-lazy-fetch before it; a Transports fetch takes the credential, ssh and askPass resets before
// its own pairs, and --upload-pack=git-upload-pack after fetch.
//
// What it costs when this fails: a run reads replace refs, the commit-graph or the fsmonitor's
// program, takes a transport, reads a bare repository it found, runs an editor or a signature
// program, lists an alternate's refs through the shell, ends a write in auto maintenance, or a verb
// that writes runs the repository's hooks or a hook its configuration names; or a -c pair of the verb's comes
// after a pin and sets it back; or a fetch runs the repository's uploadpack, askPass or credential
// helper, or a reset comes after the caller's own helper and drops it.
func TestTheArgvIsThePrefixThenTheVerb(t *testing.T) {
	t.Parallel()
	hooks := t.TempDir()
	null := os.DevNull
	prefix := []string{
		"--no-replace-objects", "-c", "core.commitGraph=false", "--no-optional-locks",
		"-c", "core.fsmonitor=false", "-c", "advice.graftFileDeprecated=false",
		"-c", "protocol.allow=never", "-c", "safe.bareRepository=explicit",
		"-c", "gc.auto=0", "-c", "maintenance.auto=false",
		"-c", "core.editor=" + null, "-c", "sequence.editor=" + null, "-c", "gpg.program=" + null,
		"-c", "gpg.openpgp.program=" + null, "-c", "gpg.x509.program=" + null, "-c", "gpg.ssh.program=" + null,
		"-c", "gpg.ssh.defaultKeyCommand=" + null, "-c", "core.alternateRefsCommand=" + null,
	}
	writes := []string{"-c", "core.hooksPath=" + hooks}
	for _, e := range []string{
		"applypatch-msg", "pre-applypatch", "post-applypatch", "pre-commit", "pre-merge-commit",
		"prepare-commit-msg", "commit-msg", "post-commit", "pre-rebase", "post-checkout", "post-merge",
		"pre-push", "pre-receive", "update", "proc-receive", "post-receive", "post-update",
		"reference-transaction", "push-to-checkout", "pre-auto-gc", "post-rewrite", "sendemail-validate",
		"fsmonitor-watchman", "p4-changelist", "p4-prepare-changelist", "p4-post-changelist",
		"p4-pre-submit", "post-index-change",
	} {
		writes = append(writes, "-c", "hook."+e+".enabled=false")
	}
	tag := NewKind("refspec", func(string) error { return nil }, func(s string) string { return "refs/tags/" + s + ":refs/tags/" + s })
	cases := []struct {
		name string
		v    Verb
		in   Input
		vals []Value
		want []string
	}{
		{"a read", revParse(), Input{}, []Value{value(t, Rev(), "main")}, slices.Concat(prefix, []string{"rev-parse", "--verify", "main"})},
		{"an Objects verb", catFile(), Input{}, []Value{value(t, OID(), oid)}, slices.Concat([]string{"--no-lazy-fetch"}, prefix, []string{"cat-file", "-t", oid})},
		{
			"a -c pair, a Joined slot and a render",
			Verb{Name: "fetch", Args: []Arg{Word("-c"), Joined("core.sshCommand=", Path()), Word("fetch"), Joined("^", Rev()), Slot(tag)}, Max: maxStdout, Writes: true, Transports: []string{"ssh"}},
			Input{Hooks: value(t, Path(), hooks)}, []Value{value(t, Path(), hooks), value(t, Rev(), "v1"), value(t, tag, "v2")},
			slices.Concat([]string{"-c", "credential.helper=", "-c", "core.sshCommand=ssh", "-c", "core.askPass=" + null, "-c", "core.sshCommand=" + hooks}, prefix,
				writes, []string{"fetch", "--upload-pack=git-upload-pack", "^v1", "refs/tags/v2:refs/tags/v2"}),
		},
		{
			"a Writes verb",
			Verb{Name: "update-ref", Args: []Arg{Word("update-ref"), Word("refs/heads/x"), Slot(OID())}, Max: maxStdout, Writes: true},
			Input{Hooks: value(t, Path(), hooks)}, []Value{value(t, OID(), oid)},
			slices.Concat(prefix, writes, []string{"update-ref", "refs/heads/x", oid}),
		},
	}
	path := standIn(t, fake.When("* version", fake.Out(gitVersion)), fake.PrintArgs())
	for _, c := range cases {
		r := &runs{}
		g := newGit(t, path, r)
		out, err := g.Run(t.Context(), t.TempDir(), c.v, c.in, c.vals...)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n"); !slices.Equal(got, c.want) {
			t.Errorf("%s: git was run with %q, want %q", c.name, got, c.want)
		}
		seen := r.list()
		if last := seen[len(seen)-1]; last.Argv[0] != path || !slices.Equal(last.Argv[1:], c.want) || last.Verb != c.v.Name || last.Code != 0 {
			t.Errorf("%s: the observer saw %+v", c.name, last)
		}
	}
}

// TestStdinReachesOnlyAStdinVerb: a Stdin verb reads Input.Stdin, and every other reads nothing,
// the null device.
//
// What it costs when this fails: a git that asks on stdin waits on the caller's terminal, or a hash
// is taken of the wrong bytes.
func TestStdinReachesOnlyAStdinVerb(t *testing.T) {
	t.Parallel()
	read := filepath.Join(t.TempDir(), "stdin")
	g := newGit(t, standIn(t, fake.When("* version", fake.Out(gitVersion)), fake.ReadStdin(read)), &runs{})
	hash := Verb{Name: "hash-object", Args: words("hash-object", "--stdin"), Max: maxStdout, Stdin: true, Writes: true}
	hooks := value(t, Path(), t.TempDir())
	for _, c := range []struct {
		v    Verb
		in   Input
		want string
	}{
		{hash, Input{Stdin: []byte("a\x00b\n"), Hooks: hooks}, "a\x00b\n"},
		{Verb{Name: "ls-files", Args: words("ls-files"), Max: maxStdout}, Input{}, ""},
	} {
		if _, err := g.Run(t.Context(), t.TempDir(), c.v, c.in); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(read); err != nil || string(b) != c.want {
			t.Errorf("%s read %q, %v, want %q", c.v.Name, b, err, c.want)
		}
	}
}

// TestEachVerbFlagSetsItsPartOfTheEnvironment: WithHome is every run's home but a NoHome verb's,
// which is Input.Home; a NoAccount verb that keeps its home reads no global configuration; an Index
// verb's index is Input.Index; GIT_ALLOW_PROTOCOL is a Transports verb's transports joined by :, and
// - for every other verb; GIT_TERMINAL_PROMPT is 0 on every run, and a Transports verb has
// GIT_ASKPASS and SSH_ASKPASS the null device and GIT_PROXY_COMMAND empty; Input.Env comes last.
//
// What it costs when this fails: a fetch reads the account's .netrc and sends its password; a verb
// meant to read no account configuration runs the account's settings; a write lands in the
// repository's own index; a verb reaches a remote by a transport it does not name.
func TestEachVerbFlagSetsItsPartOfTheEnvironment(t *testing.T) {
	t.Parallel()
	names := []string{"HOME", "GIT_CONFIG_GLOBAL", "GIT_INDEX_FILE", "EXTRA", "GIT_ALLOW_PROTOCOL", "GIT_TERMINAL_PROMPT", "GIT_ASKPASS", "SSH_ASKPASS", "GIT_PROXY_COMMAND"}
	const noPrompt = "|0|unset|unset|unset"
	path := standIn(t, fake.When("* version", fake.Out(gitVersion)), fake.PrintEnv(names...))
	account, empty, index, hooks := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "index"), t.TempDir()
	home := func(dir string) string {
		kv, err := gitenv.Home(dir)
		if err != nil {
			t.Fatal(err)
		}
		return valueOf(t, kv, "HOME")
	}
	noHome, err := gitenv.NoHome(empty)
	if err != nil {
		t.Fatal(err)
	}
	global := valueOf(t, gitenv.NoGlobalConfig(), "GIT_CONFIG_GLOBAL")
	g := newGit(t, path, &runs{}, WithHome(account))
	verb := func(f func(*Verb)) Verb {
		v := Verb{Name: "ls-files", Args: words("ls-files"), Max: maxStdout}
		f(&v)
		return v
	}
	for _, c := range []struct {
		name string
		v    Verb
		in   Input
		want string
	}{
		{"a plain verb", verb(func(*Verb) {}), Input{Env: []string{"EXTRA=1"}}, home(account) + "|unset|unset|1|-" + noPrompt},
		{"a NoAccount verb", verb(func(v *Verb) { v.NoAccount = true }), Input{}, home(account) + "|" + global + "|unset|unset|-" + noPrompt},
		{"a NoHome verb", verb(func(v *Verb) { v.NoHome, v.NoAccount = true, true }), Input{Home: value(t, Path(), empty)}, valueOf(t, noHome, "HOME") + "|" + valueOf(t, noHome, "GIT_CONFIG_GLOBAL") + "|unset|unset|-" + noPrompt},
		{"an Index verb", verb(func(v *Verb) { v.Index = true }), Input{Index: value(t, Path(), index)}, home(account) + "|unset|" + index + "|unset|-" + noPrompt},
		{"a Writes verb", verb(func(v *Verb) { v.Writes = true }), Input{Hooks: value(t, Path(), hooks)}, home(account) + "|unset|unset|unset|-" + noPrompt},
		{"a Writes verb handed a home", verb(func(v *Verb) { v.Writes = true }), Input{Hooks: value(t, Path(), hooks), Home: value(t, Path(), empty)}, valueOf(t, noHome, "HOME") + "|" + valueOf(t, noHome, "GIT_CONFIG_GLOBAL") + "|unset|unset|-" + noPrompt},
		{"a Transports verb", verb(func(v *Verb) { v.Writes, v.Transports, v.Args = true, []string{"file", "https"}, words("fetch") }), Input{Hooks: value(t, Path(), hooks)},
			home(account) + "|unset|unset|unset|file:https|0|" + os.DevNull + "|" + os.DevNull + "|"},
	} {
		out, err := g.Run(t.Context(), t.TempDir(), c.v, c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if string(out) != c.want {
			t.Errorf("%s: %s were %q, want %q", c.name, names, out, c.want)
		}
	}
}

// TestAWritesVerbHandedAHomeReadsNotTheAccounts: a real git's config --get, a Writes verb on a Git
// made WithHome, reads the account's .gitconfig, and handed an empty folder as Input.Home reads
// none: the run's home is gitenv.NoHome of Input.Home.
//
// What it costs when this fails: a caller who hands a write an empty home to keep the account's
// settings out runs it with them, the account's hooks, signing and helpers among them.
func TestAWritesVerbHandedAHomeReadsNotTheAccounts(t *testing.T) {
	t.Parallel()
	account := t.TempDir()
	writeFile(t, filepath.Join(account, ".gitconfig"), "[probe]\n\tkey = account\n", 0o600)
	g := newGit(t, gittest.GitPath(t), &runs{}, WithHome(account))
	repo := gittest.Repo(t, map[string]string{"a.txt": "a\n"}, nil)
	get := Verb{Name: "config", Args: words("config", "--get", "probe.key"), Max: maxStdout, Writes: true}
	hooks := value(t, Path(), t.TempDir())
	if out, err := g.Run(t.Context(), repo, get, Input{Hooks: hooks}); err != nil || string(out) != "account\n" {
		t.Fatalf("config --get with WithHome's home: %q, %v, want the account's value", out, err)
	}
	out, err := g.Run(t.Context(), repo, get, Input{Hooks: hooks, Home: value(t, Path(), t.TempDir())})
	if ex, ok := errors.AsType[*Exited](err); !ok || ex.Code != 1 || len(out) != 0 {
		t.Errorf("config --get with an empty Input.Home: %q, %v, want an exit of 1 and nothing", out, err)
	}
}

// valueOf is the value of name in env, which the test knows is there; "unset" stands for none, as
// PrintEnv writes it.
func valueOf(t *testing.T, env []string, name string) string {
	t.Helper()
	v := "unset"
	for _, kv := range env {
		if n, val, _ := strings.Cut(kv, "="); n == name {
			v = val
		}
	}
	return v
}
