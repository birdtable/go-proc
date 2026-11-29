package gitrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-testkit/fake"
)

// logged is a stand-in that adds each run's arguments to a log, and the log's path: a refusal that
// started git leaves a log behind.
func logged(t *testing.T) (path, log string) {
	t.Helper()
	log = filepath.Join(t.TempDir(), "log")
	return standIn(t, fake.AppendArgs(log), fake.When("* version", fake.Out(gitVersion))), log
}

// startedNothing fails t when the stand-in logged a run or the observer saw one.
func startedNothing(t *testing.T, what string, log string, r *runs) {
	t.Helper()
	if b, err := os.ReadFile(log); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s: git was started: %q, %v", what, b, err)
	}
	if got := r.list(); len(got) != 0 {
		t.Errorf("%s: the observer saw %d runs, want none", what, len(got))
	}
}

// TestNewRefusesAProgramPathItWillNotStart: a path that is empty, relative, not clean, not UTF-8, or
// holds a control character or an = is ErrProgram, and no Git is made.
//
// What it costs when this fails: a git named by a relative path or a bare name is found by the
// system's search, in the run's folder first on Windows, so a repository can hand its own git.exe.
func TestNewRefusesAProgramPathItWillNotStart(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	sep := string(filepath.Separator)
	for _, path := range []string{
		"", "git", filepath.Join("bin", "git"), base + sep + "bin" + sep + ".." + sep + "git", base + sep + "git" + sep,
		filepath.Join(base, "g\x01it"), filepath.Join(base, "g\nit"), filepath.Join(base, "a=b", "git"), base + sep + "\xff",
	} {
		if g, err := New(path); !errors.Is(err, ErrProgram) || g != nil {
			t.Errorf("New(%q): %v, want ErrProgram and no Git", path, err)
		}
	}
}

// TestNewRefusesAnOptionOutOfItsRange: a deadline not above 0 or past 10 seconds and a nil check are
// ErrValue, and a home that is no path ErrBadPath.
//
// What it costs when this fails: a deadline of 0 or a day leaves a hung git holding its caller, and
// a nil check panics on the first run.
func TestNewRefusesAnOptionOutOfItsRange(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "git")
	for name, c := range map[string]struct {
		opt  Option
		want error
	}{
		"deadline 0":        {WithDeadline(0), ErrValue},
		"deadline -1s":      {WithDeadline(-time.Second), ErrValue},
		"deadline 10s+1ns":  {WithDeadline(10*time.Second + 1), ErrValue},
		"nil check":         {WithCheck(nil), ErrValue},
		"relative home":     {WithHome("home"), ErrBadPath},
		"home not clean":    {WithHome(path + string(filepath.Separator)), ErrBadPath},
		"home with control": {WithHome(path + "\x7f"), ErrBadPath},
	} {
		if g, err := New(path, c.opt); !errors.Is(err, c.want) || g != nil {
			t.Errorf("%s: %v, want %v and no Git", name, err, c.want)
		}
	}
	if _, err := New(path, WithDeadline(10*time.Second), WithDeadline(time.Nanosecond), nil); err != nil {
		t.Errorf("the bounds of the deadline, and a nil Option: %v", err)
	}
}

// TestEveryVerbGitrunDoesNotRunStartsNothing: each rule Verb names refuses with ErrUnknownVerb, and
// git is never started.
//
// What it costs when this fails: a caller's Verb that puts -C or --git-dir after its subcommand
// runs on another repository; one that sets core.hooksPath or core.fsmonitor, or includes a file
// that sets them, runs the repository's program; one that turns auto maintenance on runs the
// programs the repository's gc.recentObjectsHook names; one whose subcommand is an alias with !
// runs a shell; one that names a git-<name> runs a program found on PATH; one that asks for help
// runs the viewer the repository's man.* names; one with a transport it may not have reaches a
// remote, or runs ext's command.
func TestEveryVerbGitrunDoesNotRunStartsNothing(t *testing.T) {
	t.Parallel()
	ok := revParse()
	with := func(f func(*Verb)) Verb { v := ok; v.Args = append([]Arg(nil), ok.Args...); f(&v); return v }
	args := func(a ...Arg) Verb { return with(func(v *Verb) { v.Args = a }) }
	cases := map[string]Verb{
		"no name":                      with(func(v *Verb) { v.Name = "" }),
		"a name in capitals":           with(func(v *Verb) { v.Name = "Rev-Parse" }),
		"a name of 65 bytes":           with(func(v *Verb) { v.Name = strings.Repeat("a", 65) }),
		"a name with a space":          with(func(v *Verb) { v.Name = "rev parse" }),
		"a cap of 0":                   with(func(v *Verb) { v.Max = 0 }),
		"a cap past 4 MiB and 96":      with(func(v *Verb) { v.Max = maxListing + blobHeader + 1 }),
		"no args":                      args(),
		"-c last":                      args(Word("-c")),
		"-c with no =":                 args(Word("-c"), Word("core.editor"), Word("rev-parse")),
		"-c with no dot":               args(Word("-c"), Word("editor=vi"), Word("rev-parse")),
		"-c of a slot alone":           args(Word("-c"), Slot(Rev()), Word("rev-parse")),
		"-c core.hooksPath":            args(Word("-c"), Word("core.hooksPath=/x"), Word("rev-parse")),
		"-c CORE.FSMONITOR":            args(Word("-c"), Word("CORE.FSMONITOR=/x"), Word("rev-parse")),
		"-c core.commitGraph joined":   args(Word("-c"), Joined("core.commitGraph=", Rev()), Word("rev-parse")),
		"-c last, after a listed pair": args(Word("-c"), Word("user.name=x"), Word("-c")),
		"-c with a NUL":                args(Word("-c"), Word("user.name=\x00"), Word("rev-parse")),
		"-c a key off the list":        args(Word("-c"), Word("a.b=c"), Word("rev-parse")),
		"-c include.path":              args(Word("-c"), Word("include.path=/x"), Word("rev-parse")),
		"-c INCLUDE.PATH joined":       args(Word("-c"), Joined("INCLUDE.PATH=", Rev()), Word("rev-parse")),
		"-c includeIf.<cond>.path":     args(Word("-c"), Word("includeIf.gitdir:/.path=/x"), Word("rev-parse")),
		"-c core.editor":               args(Word("-c"), Word("core.editor=vi"), Word("rev-parse")),
		"-c gpg.program":               args(Word("-c"), Word("gpg.program=/x"), Word("rev-parse")),
		"-c protocol.allow":            args(Word("-c"), Word("protocol.allow=always"), Word("rev-parse")),
		"-c safe.bareRepository":       args(Word("-c"), Word("safe.bareRepository=all"), Word("rev-parse")),
		"-c gc.auto, under Writes": with(func(v *Verb) {
			v.Writes, v.Args = true, []Arg{Word("-c"), Word("gc.auto=1"), Word("update-ref"), Word("refs/heads/x"), Word("HEAD")}
		}),
		"-c maintenance.auto, under Writes": with(func(v *Verb) {
			v.Writes, v.Args = true, []Arg{Word("-c"), Word("MAINTENANCE.AUTO=true"), Word("update-ref"), Word("refs/heads/x"), Word("HEAD")}
		}),
		"-c core.alternateRefsCommand": args(Word("-c"), Word("core.alternateRefsCommand=/x"), Word("rev-parse")),
		"-c a pin after a listed key":  args(Word("-c"), Word("user.name=x"), Word("-c"), Word("core.fsmonitor=/x"), Word("rev-parse")),
		"-c core.sshCommand, Writes but no Transports": with(func(v *Verb) {
			v.Writes, v.Args = true, []Arg{Word("-c"), Word("core.sshCommand=ssh"), Word("fetch"), Word("origin")}
		}),
		"Transports without Writes": with(func(v *Verb) { v.Transports = []string{"file"} }),
		"Transports on a Writes verb other than fetch": with(func(v *Verb) {
			v.Writes, v.Transports, v.Args = true, []string{"file"}, words("cat-file", "--batch-command")
		}),
		"Transports ext":                    with(func(v *Verb) { v.Writes, v.Transports = true, []string{"https", "ext"} }),
		"Transports in capitals":            with(func(v *Verb) { v.Writes, v.Transports = true, []string{"HTTPS"} }),
		"Transports with a colon":           with(func(v *Verb) { v.Writes, v.Transports = true, []string{"file:ext"} }),
		"Transports with an empty name":     with(func(v *Verb) { v.Writes, v.Transports = true, []string{""} }),
		"Transports starting with a digit":  with(func(v *Verb) { v.Writes, v.Transports = true, []string{"9p"} }),
		"Transports of a name of 33 bytes":  with(func(v *Verb) { v.Writes, v.Transports = true, []string{strings.Repeat("a", 33)} }),
		"--help after the verb":             args(Word("rev-parse"), Word("--help")),
		"--help after version":              args(Word("version"), Word("--help")),
		"--help under Writes":               with(func(v *Verb) { v.Writes, v.Args = true, words("update-ref", "--help") }),
		"--hel after the verb":              args(Word("rev-parse"), Word("--hel")),
		"--help= after the verb":            args(Word("rev-parse"), Word("--help=x")),
		"-h after the verb":                 args(Word("rev-parse"), Word("-h")),
		"help after the verb":               args(Word("cat-file"), Word("help")),
		"--man after the verb":              args(Word("rev-parse"), Word("--man")),
		"--web after the verb":              args(Word("rev-parse"), Word("--web")),
		"--info after the verb":             args(Word("rev-parse"), Word("--info")),
		"a joined - a value could make -h":  args(Word("rev-parse"), Joined("-", Rev())),
		"a joined -- a value could make it": args(Word("cat-file"), Joined("--", Rev())),
		"a joined --he":                     args(Word("rev-parse"), Joined("--he", Rev())),
		"an option before the verb":         args(Word("--git-dir=/x"), Word("rev-parse")),
		"-C before the verb":                args(Word("-C"), Word("/x"), Word("rev-parse")),
		"push":                              args(Word("push")),
		"an alias":                          args(Word("lg")),
		"a git-<name> program":              args(Word("x-y")),
		"a slot for the subcommand":         args(Slot(Rev())),
		"only -c pairs":                     args(Word("-c"), Word("user.name=c")),
		"-C after the verb":                 args(Word("rev-parse"), Word("-C"), Word("/x")),
		"--git-dir= after the verb":         args(Word("rev-parse"), Word("--git-dir=/x")),
		"--work-tree after the verb":        args(Word("rev-parse"), Word("--work-tree"), Word("/x")),
		"--exec-path= after the verb":       args(Word("rev-parse"), Word("--exec-path=/x")),
		"--namespace after the verb":        args(Word("rev-parse"), Word("--namespace"), Word("x")),
		"--config-env after the verb":       args(Word("rev-parse"), Word("--config-env=a.b=X")),
		"an empty word":                     args(Word("rev-parse"), Word("")),
		"a word with a NUL":                 args(Word("rev-parse"), Word("a\x00b")),
		"a slot with no kind":               args(Word("rev-parse"), Slot(Kind{})),
		"a joined slot with no kind":        args(Word("rev-parse"), Joined("^", Kind{})),
		"a joined prefix with a NUL":        args(Word("rev-parse"), Joined("^\x00", Rev())),
	}
	path, log := logged(t)
	r := &runs{}
	g := newGit(t, path, r)
	root := t.TempDir()
	for name, v := range cases {
		if _, err := g.Run(t.Context(), root, v, Input{}, value(t, Rev(), "main")); !errors.Is(err, ErrUnknownVerb) {
			t.Errorf("%s: %v, want ErrUnknownVerb", name, err)
		}
	}
	startedNothing(t, "a verb gitrun does not run", log, r)
	if _, err := g.Run(t.Context(), root, ok, Input{}, value(t, Rev(), "main")); err != nil {
		t.Errorf("the verb every case changes one thing of: %v", err)
	}
}

// TestAnInputTheVerbDoesNotTakeStartsNothing: an Input the verb's flags do not take, one they need
// and is missing, and an Env entry Input refuses are ErrSlots, and git is never started.
//
// What it costs when this fails: a caller's GIT_DIR, HOME or LC_ALL undoes the bare environment;
// a verb that writes runs with no hooks folder, so the repository's hooks run.
func TestAnInputTheVerbDoesNotTakeStartsNothing(t *testing.T) {
	t.Parallel()
	dir := value(t, Path(), t.TempDir())
	plain, objects := revParse(), catFile()
	writes := Verb{Name: "update-ref", Args: words("update-ref", "refs/heads/x", oid), Max: maxStdout, Writes: true}
	index := Verb{Name: "ls-files", Args: words("ls-files", "--stage"), Max: maxStdout, Index: true}
	noHome := Verb{Name: "fetch", Args: words("fetch", "origin"), Max: maxStdout, Writes: true, NoHome: true, Long: true}
	env := func(e ...string) Input { return Input{Env: e} }
	cases := []struct {
		name string
		v    Verb
		in   Input
	}{
		{"stdin for a verb that reads none", plain, Input{Stdin: []byte{}}},
		{"an index for a verb that runs on none", plain, Input{Index: dir}},
		{"no index for an Index verb", index, Input{}},
		{"no hooks for a Writes verb", writes, Input{}},
		{"hooks for a verb that writes nothing", objects, Input{Hooks: dir}},
		{"no home for a NoHome verb", noHome, Input{Hooks: dir}},
		{"a home for a verb that neither has NoHome nor writes", plain, Input{Home: dir}},
		{"an index that is a Rev", index, Input{Index: value(t, Rev(), "main")}},
		{"hooks that are a caller's kind", writes, Input{Hooks: value(t, NewKind("p", func(string) error { return nil }, nil), dir.text)}},
		{"no =", plain, env("NAME")},
		{"an empty name", plain, env("=x")},
		{"a name that starts with a digit", plain, env("1A=x")},
		{"a name with a dash", plain, env("A-B=x")},
		{"a NUL in the value", plain, env("A=\x00")},
		{"GIT_DIR", plain, env("GIT_DIR=/x")},
		{"git_dir", plain, env("git_dir=/x")},
		{"GIT_CONFIG_PARAMETERS", plain, env("GIT_CONFIG_PARAMETERS='core.hooksPath'='/x'")},
		{"HOME", plain, env("HOME=/x")},
		{"UserProfile", plain, env("UserProfile=/x")},
		{"HOMEDRIVE", plain, env("HOMEDRIVE=C:")},
		{"HOMEPATH", plain, env("HOMEPATH=/x")},
		{"XDG_CONFIG_HOME", plain, env("XDG_CONFIG_HOME=/x")},
		{"netrc", plain, env("netrc=/x")},
		{"LC_ALL", plain, env("LC_ALL=tr_TR.UTF-8")},
		{"SSH_ASKPASS", plain, env("ssh_askpass=/x")},
		{"a name twice", plain, env("A=1", "a=2")},
	}
	path, log := logged(t)
	r := &runs{}
	g := newGit(t, path, r)
	root := t.TempDir()
	for _, c := range cases {
		var vals []Value
		switch c.v.Name {
		case plain.Name:
			vals = []Value{value(t, Rev(), "main")}
		case objects.Name:
			vals = []Value{value(t, OID(), oid)}
		}
		if _, err := g.Run(t.Context(), root, c.v, c.in, vals...); !errors.Is(err, ErrSlots) {
			t.Errorf("%s: %v, want ErrSlots", c.name, err)
		}
	}
	startedNothing(t, "an input the verb does not take", log, r)
}

// TestAValueOutsideItsSlotStartsNothing: a value of another kind, the zero Value, one too many or too
// few are ErrSlots; a written value that is empty, holds a NUL, or starts with - at a Slot, or,
// without Writes, holds %G or %(signature with its slot's fixed text, is ErrValue; a folder that is
// no path is ErrBadPath. git is never started.
//
// What it costs when this fails: a caller's text reaches git's argv as an option, --upload-pack=
// among them, which runs a program; a caller's format has a read check a signature.
func TestAValueOutsideItsSlotStartsNothing(t *testing.T) {
	t.Parallel()
	any := func(string) error { return nil }
	dash := NewKind("dash", any, func(s string) string { return "-" + s })
	empty := NewKind("empty", any, func(string) string { return "" })
	nul := NewKind("nul", any, func(s string) string { return s + "\x00" })
	text := NewKind("text", any, nil)
	slot := func(k Kind) Verb {
		return Verb{Name: "rev-parse", Args: []Arg{Word("rev-parse"), Slot(k)}, Max: maxStdout}
	}
	format := func(fixed string) Verb {
		return Verb{Name: "rev-list", Args: []Arg{Word("rev-list"), Joined("--format="+fixed, text), Word("HEAD")}, Max: maxStdout}
	}
	rev := value(t, Rev(), "main")
	cases := []struct {
		name string
		v    Verb
		vals []Value
		want error
	}{
		{"a Rev at an OID slot", slot(OID()), []Value{rev}, ErrSlots},
		{"a Path at a Rev slot", slot(Rev()), []Value{value(t, Path(), t.TempDir())}, ErrSlots},
		{"a TagName at a Rev slot", slot(Rev()), []Value{value(t, TagName(), "v1")}, ErrSlots},
		{"the zero Value", slot(Rev()), []Value{{}}, ErrSlots},
		{"one kind's value at another of its name and check", slot(NewKind("dash", any, nil)), []Value{value(t, dash, "x")}, ErrSlots},
		{"no value", slot(Rev()), nil, ErrSlots},
		{"a value too many", slot(Rev()), []Value{rev, rev}, ErrSlots},
		{"a value written with a -", slot(dash), []Value{value(t, dash, "x")}, ErrValue},
		{"a value written empty", slot(empty), []Value{value(t, empty, "x")}, ErrValue},
		{"a value written with a NUL", slot(nul), []Value{value(t, nul, "x")}, ErrValue},
		{"a format value with %G", format(""), []Value{value(t, text, "%H %G?")}, ErrValue},
		{"a format value with %(signature", format(""), []Value{value(t, text, "%(signature:signer)")}, ErrValue},
		{"a format value that ends a fixed % as %G", format("%"), []Value{value(t, text, "GG")}, ErrValue},
		{"a format value with %(*signature", format(""), []Value{value(t, text, "%(*signature)")}, ErrValue},
		{"a format value that ends a fixed %( as %(*signature", format("%("), []Value{value(t, text, "*signature)")}, ErrValue},
	}
	path, log := logged(t)
	r := &runs{}
	g := newGit(t, path, r)
	root := t.TempDir()
	for _, c := range cases {
		if _, err := g.Run(t.Context(), root, c.v, Input{}, c.vals...); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	for _, dir := range []string{"", "repo", root + string(filepath.Separator) + "." + string(filepath.Separator) + "x", root + "\n"} {
		if _, err := g.Run(t.Context(), dir, revParse(), Input{}, rev); !errors.Is(err, ErrBadPath) {
			t.Errorf("the folder %q: %v, want ErrBadPath", dir, err)
		}
		if err := g.Ready(t.Context(), dir); !errors.Is(err, ErrBadPath) {
			t.Errorf("Ready in %q: %v, want ErrBadPath", dir, err)
		}
	}
	startedNothing(t, "a value outside its slot", log, r)
	joined := Verb{Name: "rev-parse", Args: []Arg{Word("rev-parse"), Joined("--prefix=", dash)}, Max: maxStdout}
	if _, err := g.Run(t.Context(), root, joined, Input{}, value(t, dash, "x")); err != nil {
		t.Errorf("a value written with a - after a fixed prefix: %v", err)
	}
	signed := format("")
	signed.Writes = true
	if _, err := g.Run(t.Context(), root, signed, Input{Hooks: value(t, Path(), t.TempDir())}, value(t, text, "%G?")); err != nil {
		t.Errorf("a format value with %%G under Writes: %v", err)
	}
}

// TestACheckThatFailsOrAnswersNoPathStartsNothing: WithCheck's error is the run's, as it gave it,
// and a path it answers that New would refuse is ErrProgram; git is never started. A path it
// answers that New takes is the one started.
//
// What it costs when this fails: a check that found the git gone, or swapped, still has the run go
// on, at a path no one checked.
func TestACheckThatFailsOrAnswersNoPathStartsNothing(t *testing.T) {
	t.Parallel()
	path, log := logged(t)
	gone := errors.New("the git was replaced")
	for name, c := range map[string]struct {
		check func(context.Context, string) (string, error)
		want  error
	}{
		"an error":        {func(context.Context, string) (string, error) { return "", gone }, gone},
		"a relative path": {func(context.Context, string) (string, error) { return "git", nil }, ErrProgram},
		"a path with =":   {func(_ context.Context, p string) (string, error) { return p + "=x", nil }, ErrProgram},
	} {
		r := &runs{}
		g := newGit(t, path, r, WithCheck(c.check))
		if _, err := g.Run(t.Context(), t.TempDir(), revParse(), Input{}, value(t, Rev(), "main")); !errors.Is(err, c.want) {
			t.Errorf("%s, from Run: %v, want %v", name, err, c.want)
		}
		if err := g.Ready(t.Context(), t.TempDir()); !errors.Is(err, c.want) {
			t.Errorf("%s, from Ready: %v, want %v", name, err, c.want)
		}
		startedNothing(t, name, log, r)
	}
	other := standIn(t)
	r := &runs{}
	g := newGit(t, path, r, WithCheck(func(context.Context, string) (string, error) { return other, nil }))
	if _, err := g.Run(t.Context(), t.TempDir(), revParse(), Input{}, value(t, Rev(), "main")); err != nil {
		t.Fatal(err)
	}
	if got := r.list(); len(got) != 1 || got[0].Argv[0] != other {
		t.Errorf("the check answered %s, and the runs were %v", other, got)
	}
}
