package proc

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// exampleBody is the body of the first Example function in example, each line with one leading
// tab taken off, as a go block of a README shows it.
func exampleBody(example []byte) ([]byte, bool) {
	_, rest, ok := bytes.Cut(example, []byte("\nfunc Example"))
	if !ok {
		return nil, false
	}
	_, rest, ok = bytes.Cut(rest, []byte("{\n"))
	if !ok {
		return nil, false
	}
	body, _, ok := bytes.Cut(rest, []byte("\n}\n"))
	if !ok {
		return nil, false
	}
	lines := bytes.Split(body, []byte("\n"))
	for i, l := range lines {
		lines[i] = bytes.TrimPrefix(l, []byte("\t"))
	}
	return bytes.Join(lines, []byte("\n")), true
}

// TestTheREADMEsQuickStartsAreTheirPackagesExamples: the quick start of the root's README, of keep's
// and of service's is each a go block equal to the body of an Example the suite compiles: ExampleRun,
// which it runs too, keep's, and for service the second consumer's, as service's own tests import
// nothing but service. The control: a body with one line changed is not in its README.
//
// What it costs when this fails: a reader copies a quick start that no longer compiles, or no longer
// does what the README says it does.
func TestTheREADMEsQuickStartsAreTheirPackagesExamples(t *testing.T) {
	t.Parallel()
	block := func(body []byte) []byte {
		return slices.Concat([]byte("```go\n"), body, []byte("\n```\n"))
	}
	for _, c := range []struct{ readme, example string }{
		{"../README.md", "example_test.go"},
		{"../keep/README.md", "../keep/example_test.go"},
		{"../service/README.md", "../internal/example/secondconsumer/example_test.go"},
	} {
		readme, err := os.ReadFile(c.readme)
		if err != nil {
			t.Fatal(err)
		}
		example, err := os.ReadFile(c.example)
		if err != nil {
			t.Fatal(err)
		}
		body, ok := exampleBody(example)
		if !ok {
			t.Errorf("%s has no Example function", c.example)
			continue
		}
		if !bytes.Contains(readme, block(body)) {
			t.Errorf("%s has no go block equal to the body of %s's Example", c.readme, c.example)
		}
		changed := bytes.Replace(body, []byte("err"), []byte("e"), 1)
		if bytes.Equal(changed, body) {
			t.Errorf("the control found no err in %s's Example to change", c.example)
		}
		if bytes.Contains(readme, block(changed)) {
			t.Errorf("%s holds %s's Example body with one line changed", c.readme, c.example)
		}
	}
}

// readmeRefs matches what an outside reader of a README cannot follow: an issue or pull request
// number (a # and a digit), a decision id (two to four capitals, a dash and a number, so Apache-2.0
// is not one), and each of words, whole and in any case. The words are an argument, so this file
// names none of what the check is used to keep out.
func readmeRefs(words ...string) *regexp.Regexp {
	pattern := `#[0-9]|\b[A-Z]{2,4}-[0-9]`
	if len(words) > 0 {
		quoted := make([]string, len(words))
		for i, w := range words {
			quoted[i] = regexp.QuoteMeta(w)
		}
		pattern += `|(?i:\b(?:` + strings.Join(quoted, "|") + `)\b)`
	}
	return regexp.MustCompile(pattern)
}

// readmes is every README.md of the repository by its path from the repository's root, the root's
// included, found by a walk of root that skips every folder whose name starts with a dot.
func readmes(t *testing.T, root string) map[string][]byte {
	t.Helper()
	found := map[string][]byte{}
	err := fs.WalkDir(os.DirFS(root), ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && p != "." && strings.HasPrefix(d.Name(), "."):
			return fs.SkipDir
		case !d.IsDir() && d.Name() == "README.md":
			b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
			if err != nil {
				return err
			}
			found[p] = b
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// TestTheREADMENamesNoTicketOrDecision: no README.md of the repository, the root's or a package's,
// names an issue, pull request or decision number, or a word of the list readmeRefs is given, here
// two made-up words, in any case; the walk finds the root's README and load's, a folder down; the
// planted lines with one are each found, and a plain line, which holds a listed word only
// inside a longer one, is not.
//
// What it costs when this fails: an outside reader meets a reference to a tracker or a ruling they
// cannot open, in place of what the library does, or a listed word the check was given to keep out.
func TestTheREADMENamesNoTicketOrDecision(t *testing.T) {
	t.Parallel()
	// The list is two made-up words, so this file names none the check is used to keep out.
	refs := readmeRefs("zorvex", "quillon")
	all := readmes(t, "..")
	for _, must := range []string{"README.md", "load/README.md"} {
		if _, ok := all[must]; !ok {
			t.Fatalf("the walk did not reach %s: it read %d READMEs", must, len(all))
		}
	}
	for p, readme := range all {
		if m := refs.FindAll(readme, -1); len(m) != 0 {
			t.Errorf("%s names %q", p, m)
		}
	}
	for _, line := range []string{"as widget#25 says", "ruled in XR-27", "under QB-5", "the zorvex's", "The Zorvex", "a QUILLON wrapper", "moved from Quillon"} {
		if !refs.MatchString(line) {
			t.Errorf("the planted line %q is not found", line)
		}
	}
	if refs.MatchString("a tree of 32 hex digits, under Apache-2.0, with a Zorvexed flag and quillons") {
		t.Error("a plain line is found")
	}
}

// securityHeading is the README's line that heads how to report a security problem, and
// securityLink the file that section points the reader to.
const (
	securityHeading = "\n## Security\n"
	securityLink    = "(SECURITY.md)"
)

// saysHowToReportSecurity is whether readme has the security heading as a whole line of its own,
// with a link to SECURITY.md after it.
func saysHowToReportSecurity(readme []byte) bool {
	_, after, ok := bytes.Cut(readme, []byte(securityHeading))
	return ok && bytes.Contains(after, []byte(securityLink))
}

// TestTheREADMESaysHowToReportASecurityProblem: the README has its Security heading as a line of
// its own, with a link to SECURITY.md below it, and a README with the heading taken out, turned
// into a third-level one, or without the link after it, is found to lack it.
//
// What it costs when this fails: a reader has no way to learn that a security problem is reported
// privately, and may post one with a working exploit in a public issue.
func TestTheREADMESaysHowToReportASecurityProblem(t *testing.T) {
	t.Parallel()
	readme, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	if !saysHowToReportSecurity(readme) {
		t.Errorf("README.md has no %q line followed by a link %s", securityHeading[1:len(securityHeading)-1], securityLink)
	}
	if _, err := os.Stat("../SECURITY.md"); err != nil {
		t.Errorf("the README links SECURITY.md, which is not there: %v", err)
	}
	for _, planted := range []string{
		"## License\n\nSee [SECURITY.md](SECURITY.md).\n",
		"### Security\n\nSee [SECURITY.md](SECURITY.md).\n",
		"## Security soon\n\nSee [SECURITY.md](SECURITY.md).\n",
		"## Security\n\nOpen an issue.\n",
		"See [SECURITY.md](SECURITY.md).\n\n## Security\n\nOpen an issue.\n",
	} {
		if saysHowToReportSecurity([]byte("# go-proc\n\n" + planted)) {
			t.Errorf("a README with only %q is found to say how to report a security problem", planted)
		}
	}
}
