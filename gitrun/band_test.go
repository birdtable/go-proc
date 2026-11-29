package gitrun

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/birdtable/go-testkit/fake"
)

// versioned is a stand-in that prints line as its version, answers the promisor read by promisor,
// and prints its arguments for every other run.
func versioned(t *testing.T, line string, promisor ...fake.Step) string {
	t.Helper()
	steps := []fake.Step{fake.When("* version", fake.Out(line))}
	if promisor != nil {
		steps = append(steps, fake.When("* config -z --get-regexp *", promisor...))
	}
	return standIn(t, append(steps, fake.PrintArgs())...)
}

// noKey is what git config prints when no key matches: nothing, and exit 1.
func noKey() []fake.Step { return []fake.Step{fake.Exit(1)} }

// TestEachBandRunsWhatItsVersionAllows: before 2.38 no verb that reads objects runs (TooOld); from
// 2.38 to 2.43 one runs only where no promisor remote is named (PartialClone), and with no
// --no-lazy-fetch, which such a git lacks; from 2.44 every one runs with --no-lazy-fetch, and the
// configuration is not read. A verb that reads no object runs on every version.
//
// What it costs when this fails: a git before 2.44 in a partial clone fetches a missing object
// from the promisor remote on a read, over the network, with the account's credentials.
func TestEachBandRunsWhatItsVersionAllows(t *testing.T) {
	t.Parallel()
	promisor := []fake.Step{fake.OutBytes([]byte("remote.origin.promisor\ntrue\x00"))}
	cases := []struct {
		name, line string
		promisor   []fake.Step
		reason     Reason
		verbs      []string
		noLazy     bool
	}{
		{"2.37.9", "git version 2.37.9\n", nil, TooOld, []string{"version"}, false},
		{"2.43.0, no promisor", "git version 2.43.0\n", noKey(), 0, []string{"version", "config-promisor", "config-promisor", "cat-file"}, false},
		{"2.38.0 (Apple Git-1), a promisor", "git version 2.38.0 (Apple Git-1)\n", promisor, PartialClone, []string{"version", "config-promisor", "config-promisor"}, false},
		{"2.44.0.windows.1", "git version 2.44.0.windows.1\n", nil, 0, []string{"version", "cat-file"}, true},
		{"3.0.0.rc2", "git version 3.0.0.rc2\n", nil, 0, []string{"version", "cat-file"}, true},
	}
	for _, c := range cases {
		r := &runs{}
		g := newGit(t, versioned(t, c.line, c.promisor...), r)
		root := t.TempDir()
		err := g.Ready(t.Context(), root)
		out, runErr := g.Run(t.Context(), root, catFile(), Input{}, value(t, OID(), oid))
		if c.reason != 0 {
			for _, e := range []error{err, runErr} {
				if nr, ok := errors.AsType[*NotReady](e); !ok || nr.Reason != c.reason || nr.Found == "" || nr.Fix() == "" {
					t.Errorf("%s: %v, want NotReady for reason %d with the version found and a fix", c.name, e, c.reason)
				}
			}
		} else if err != nil || runErr != nil {
			t.Errorf("%s: Ready %v, Run %v, want both nil", c.name, err, runErr)
		}
		if got := r.verbs(); !slices.Equal(got, c.verbs) {
			t.Errorf("%s: the runs were %q, want %q", c.name, got, c.verbs)
		}
		if runErr == nil && strings.HasPrefix(string(out), "--no-lazy-fetch\n") != c.noLazy {
			t.Errorf("%s: cat-file ran with %q, want --no-lazy-fetch first: %t", c.name, out, c.noLazy)
		}
		if _, err := g.Run(t.Context(), root, revParse(), Input{}, value(t, Rev(), "main")); err != nil {
			t.Errorf("%s: a verb that reads no object: %v", c.name, err)
		}
	}
}

// TestABareVerbsBandCheckReadsTheBareRepository: on a git from 2.38 to 2.43, the promisor read for
// a Bare verb runs with GIT_DIR at the verb's folder, as the verb does, and a promisor it finds is a
// *NotReady, PartialClone; the read for a verb without Bare has no GIT_DIR.
//
// What it costs when this fails: the read finds no repository in a bare one's folder, reads no
// configuration, and the verb runs on a git that fetches a missing object from the promisor.
func TestABareVerbsBandCheckReadsTheBareRepository(t *testing.T) {
	t.Parallel()
	promisor := []fake.Step{fake.OutBytes([]byte("remote.origin.promisor\ntrue\x00"))}
	for _, bare := range []bool{true, false} {
		r := &runs{}
		g := newGit(t, versioned(t, "git version 2.43.0\n", promisor...), r)
		dir := t.TempDir()
		v := catFile()
		v.Bare = bare
		_, err := g.Run(t.Context(), dir, v, Input{}, value(t, OID(), oid))
		if nr, ok := errors.AsType[*NotReady](err); !ok || nr.Reason != PartialClone {
			t.Errorf("Bare %t: %v, want NotReady PartialClone", bare, err)
		}
		for _, x := range r.list() {
			if x.Verb == "config-promisor" && slices.Contains(x.Env, "GIT_DIR="+dir) != bare {
				t.Errorf("Bare %t: the promisor read ran with %q", bare, x.Env)
			}
		}
		if got := r.verbs(); !slices.Equal(got, []string{"version", "config-promisor"}) {
			t.Errorf("Bare %t: the runs were %q", bare, got)
		}
	}
}

// TestAWritesVerbRunsOnlyWhereNoHookAConfigurationNamesCanRun: a Writes verb on git 2.54 is a
// *NotReady, HookConfig, with the version found and a fix, and only the version read starts; on
// any other version it runs, and a verb without Writes runs on 2.54.
//
// What it costs when this fails: git 2.54 runs a hook the repository's configuration names
// (hook.<name>.command) beside the empty hooks folder, which no setting of 2.54 turns off, so a
// write runs a program of the repository's choosing.
func TestAWritesVerbRunsOnlyWhereNoHookAConfigurationNamesCanRun(t *testing.T) {
	t.Parallel()
	write := Verb{Name: "update-ref", Args: words("update-ref", "refs/heads/x", oid), Max: maxStdout, Writes: true}
	for _, c := range []struct {
		line string
		off  bool
	}{
		{"git version 2.53.2\n", true},
		{"git version 2.54.0\n", false},
		{"git version 2.54.1 (Apple Git-150)\n", false},
		{"git version 2.55.0\n", true},
		{"git version 3.0.0.rc2\n", true},
	} {
		r := &runs{}
		g := newGit(t, versioned(t, c.line), r)
		_, err := g.Run(t.Context(), t.TempDir(), write, Input{Hooks: value(t, Path(), t.TempDir())})
		want := []string{"version", "update-ref"}
		if c.off {
			if err != nil {
				t.Errorf("%q: %v, want a run", c.line, err)
			}
		} else {
			want = want[:1]
			if nr, ok := errors.AsType[*NotReady](err); !ok || nr.Reason != HookConfig || nr.Found == "" || nr.Fix() == "" {
				t.Errorf("%q: %v, want NotReady HookConfig with the version found and a fix", c.line, err)
			}
		}
		if got := r.verbs(); !slices.Equal(got, want) {
			t.Errorf("%q: the runs were %q, want %q", c.line, got, want)
		}
		if _, err := g.Run(t.Context(), t.TempDir(), revParse(), Input{}, value(t, Rev(), "main")); err != nil {
			t.Errorf("%q: a verb without Writes: %v", c.line, err)
		}
	}
}

// TestAVersionGitDoesNotPrintIsFailed: what is not one version line as git prints it is a *Failed,
// and no verb that reads objects runs; so is a version that could not be read at all.
//
// What it costs when this fails: a stand-in or a wrapper that prints "git version 9" is taken for a
// git with --no-lazy-fetch, and a partial clone fetches.
func TestAVersionGitDoesNotPrintIsFailed(t *testing.T) {
	t.Parallel()
	for _, line := range []string{
		"git version 2.56", "git version 2.56.0-dirty", "2.56.0\n", "git version 2.56.0 extra\n", "git version v2.56.0\n",
		"git version 02.56.0\n", "git version 2.56.0\nmore\n", "git version 2.56.0", "", "git version 2.56.0.rc1.windows.1.x\n",
	} {
		r := &runs{}
		g := newGit(t, versioned(t, line), r)
		if _, err := g.Run(t.Context(), t.TempDir(), catFile(), Input{}, value(t, OID(), oid)); !failed(err) {
			t.Errorf("git version printing %q: %v, want a *Failed", line, err)
		}
		if got := r.verbs(); !slices.Equal(got, []string{"version"}) {
			t.Errorf("git version printing %q, and the runs were %q", line, got)
		}
	}
	g := newGit(t, standIn(t, fake.Exit(129)), &runs{})
	if err := g.Ready(t.Context(), t.TempDir()); !failed(err) || !errors.As(err, new(*Exited)) {
		t.Errorf("a version that exits 129: %v, want a *Failed of an *Exited", err)
	}
}

// TestAPromisorReadThatFailsIsFailed: on a git from 2.38 to 2.43, a configuration read that exits
// other than 1 with nothing said, or that matches and prints nothing, is a *Failed, never read as
// no promisor.
//
// What it costs when this fails: a configuration git could not parse is taken as naming no promisor,
// and a partial clone fetches.
func TestAPromisorReadThatFailsIsFailed(t *testing.T) {
	t.Parallel()
	for name, steps := range map[string][]fake.Step{
		"exit 128":             {fake.Err("fatal: bad config line 1\n"), fake.Exit(128)},
		"exit 1 with a word":   {fake.Err("error: x\n"), fake.Exit(1)},
		"exit 0 with no match": {},
	} {
		r := &runs{}
		g := newGit(t, versioned(t, "git version 2.40.1\n", steps...), r)
		if err := g.Ready(t.Context(), t.TempDir()); !failed(err) {
			t.Errorf("%s: %v, want a *Failed", name, err)
		}
	}
}

// TestTheVersionIsReadOnceForEachPath: a Git reads the version of the git it starts once, and again
// when its check answers another path.
//
// What it costs when this fails: every read starts git twice; or a check that swaps the git keeps
// the band of the one before.
func TestTheVersionIsReadOnceForEachPath(t *testing.T) {
	t.Parallel()
	old, current := versioned(t, "git version 2.30.0\n"), versioned(t, gitVersion)
	var mu sync.Mutex
	next := current
	r := &runs{}
	g := newGit(t, current, r, WithCheck(func(_ context.Context, _ string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		return next, nil
	}))
	root := t.TempDir()
	for range 3 {
		if err := g.Ready(t.Context(), root); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	next = old
	mu.Unlock()
	if err := g.Ready(t.Context(), root); !errors.As(err, new(*NotReady)) {
		t.Errorf("Ready once the check answers a git before 2.38: %v, want NotReady", err)
	}
	if got := r.verbs(); !slices.Equal(got, []string{"version", "version"}) {
		t.Errorf("the runs were %q, want the version read once for each path", got)
	}
}

// TestRunAndReadyAreSafeForConcurrentUse: one Git runs Ready and verbs that read objects and verbs
// that read none from many goroutines at once, each answered as it would be alone. Under -race it
// fails on any access to the band without its lock.
//
// What it costs when this fails: a Git shared by a server's handlers reads a band half written, and
// runs a verb with the wrong flags.
func TestRunAndReadyAreSafeForConcurrentUse(t *testing.T) {
	t.Parallel()
	r := &runs{}
	g := newGit(t, versioned(t, "git version 2.42.0\n", noKey()...), r)
	root := t.TempDir()
	var wg sync.WaitGroup
	errs := make(chan error, 3*16)
	for range 16 {
		wg.Go(func() { errs <- g.Ready(t.Context(), root) })
		wg.Go(func() {
			_, err := g.Run(t.Context(), root, catFile(), Input{}, value(t, OID(), oid))
			errs <- err
		})
		wg.Go(func() {
			_, err := g.Run(t.Context(), root, revParse(), Input{}, value(t, Rev(), "main"))
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	count := map[string]int{}
	for _, v := range r.verbs() {
		count[v]++
	}
	if count["cat-file"] != 16 || count["rev-parse"] != 16 || count["config-promisor"] != 32 || count["version"] < 1 || count["version"] > 32 {
		t.Errorf("the runs were %v", count)
	}
}

// failed is whether err is a *Failed.
func failed(err error) bool {
	_, ok := errors.AsType[*Failed](err)
	return ok
}

// TestNotReadyAndFailedSayWhatAndHow: each Reason has its own text and a fix, and Failed names what
// was asked and unwraps to its cause.
//
// What it costs when this fails: a caller that prints the fix prints nothing, or a cause hidden by
// Failed no longer matches errors.Is.
func TestNotReadyAndFailedSayWhatAndHow(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for r := TooOld; r <= HookConfig; r++ {
		e := &NotReady{Reason: r, Found: "2.30.0", Missing: "user.name"}
		if e.Error() == "" || e.Fix() == "" || seen[e.Error()] || seen[e.Fix()] {
			t.Errorf("reason %d: %q, fix %q, one empty or another reason's", r, e.Error(), e.Fix())
		}
		seen[e.Error()], seen[e.Fix()] = true, true
	}
	if e := (&NotReady{Reason: HookConfig + 1}); e.Fix() != "" || !strings.Contains(e.Error(), "reason 8") {
		t.Errorf("an unknown reason: %q, fix %q", e.Error(), e.Fix())
	}
	cause := errors.New("cause")
	f := &Failed{What: "git version could not be read", Err: cause}
	if !errors.Is(f, cause) || f.Error() != "git version could not be read: cause" {
		t.Errorf("Failed: %q", f)
	}
}
