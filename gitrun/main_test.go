package gitrun

import (
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/birdtable/go-testkit"
	"github.com/birdtable/go-testkit/fake"
)

// TestMain starts the tests from the environment testkit.Main makes: no GIT_ variable, no setting of
// the person's, and the home, temp and XDG_ folders beneath one removed after the run. The stand-ins
// for git are built under it.
func TestMain(m *testing.M) {
	// go-proc's policy: a go a test starts reads no workspace. testkit pins none, so it is set here and kept.
	if err := os.Setenv("GOWORK", "off"); err != nil {
		panic(err)
	}
	code, err := testkit.Main(m, testkit.Keep("GOWORK"))
	if err != nil {
		panic(err)
	}
	os.Exit(code)
}

// gitVersion is the version every stand-in prints but where a test says otherwise: one with
// --no-lazy-fetch.
const gitVersion = "git version 2.47.1\n"

// standIn is a stand-in for git in a folder of its own, doing steps, and its path.
func standIn(t *testing.T, steps ...fake.Step) string {
	t.Helper()
	return fake.Program(t, t.TempDir(), "git", steps...)
}

// runs is every run a Git handed to proc.Run, as its observer saw them.
type runs struct {
	mu  sync.Mutex
	all []Ran
}

func (r *runs) option() Option {
	return WithOnRun(func(x Ran) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.all = append(r.all, x)
	})
}

func (r *runs) list() []Ran {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.all)
}

// verbs is the names of the verbs run, in order.
func (r *runs) verbs() []string {
	var out []string
	for _, x := range r.list() {
		out = append(out, x.Verb)
	}
	return out
}

// newGit is a Git at path whose runs r records, with opts.
func newGit(t *testing.T, path string, r *runs, opts ...Option) *Git {
	t.Helper()
	g, err := New(path, append([]Option{r.option()}, opts...)...)
	if err != nil {
		t.Fatalf("New(%q): %v", path, err)
	}
	return g
}

// value is s as a Value of k, which the test knows k takes.
func value(t *testing.T, k Kind, s string) Value {
	t.Helper()
	v, err := k.Value(s)
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return v
}

// revParse is a caller's verb that reads no object: rev-parse of one Rev.
func revParse() Verb {
	return Verb{Name: "rev-parse", Args: []Arg{Word("rev-parse"), Word("--verify"), Slot(Rev())}, Max: maxStdout}
}

// catFile is a caller's verb that reads objects.
func catFile() Verb {
	return Verb{Name: "cat-file", Args: []Arg{Word("cat-file"), Word("-t"), Slot(OID())}, Max: maxStdout, Objects: true}
}

// oid is an object name.
const oid = "0123456789abcdef0123456789abcdef01234567"
