package gitrun

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// TestEachKindTakesOnlyItsOwnTexts: Rev, TagName, OID and Path take the texts their docs name and
// refuse every other with their own error; a caller's kind refuses what its check refuses, and
// every empty text or one with a NUL whatever its check says; a kind with no check, and the zero
// Kind, refuse every text.
//
// What it costs when this fails: a revision "--upload-pack=x", "HEAD@{1}" or "a..b" reaches git as
// an option or a range; a path with a line end splits a configuration value.
func TestEachKindTakesOnlyItsOwnTexts(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sep := string(filepath.Separator)
	anyText := NewKind("any", func(string) error { return nil }, nil)
	digits := NewKind("digits", func(s string) error {
		if strings.Trim(s, "0123456789") != "" {
			return errors.New("not digits")
		}
		return nil
	}, nil)
	for _, c := range []struct {
		kind  string
		k     Kind
		takes []string
		not   []string
		err   error
	}{
		{
			"Rev", Rev(),
			[]string{"main", "v1.2.3", "refs/heads/a-b", "HEAD", "@", oid, "a/b.c", strings.Repeat("a", 255)},
			[]string{
				"", "-x", "--upload-pack=x", "/a", ".a", "a..b", "a@{1}", "a//b", "a/.b", "a/", "a.", "a.lock", "a b", "a\tb",
				"a\\b", "a~1", "a^", "a:b", "a?", "a*", "a[", "a\x7f", "é", strings.Repeat("a", 256),
			},
			ErrBadRev,
		},
		{"TagName", TagName(), []string{"v1", "release/2"}, []string{"HEAD", "@", "refs/tags/v1", "-v1", "v1.lock"}, ErrBadRev},
		{
			"OID", OID(),
			[]string{oid, strings.Repeat("ab", 32)},
			[]string{"", oid[:39], oid + "0", strings.ToUpper(oid), oid[:39] + "g", strings.Repeat("a", 63)},
			ErrValue,
		},
		{
			"Path", Path(),
			[]string{root, filepath.Join(root, "a b", "ü")},
			[]string{"", "a", root + sep, root + sep + "." + sep + "a", root + sep + ".." + sep + "a", root + "\n", root + "\x00", root + "\xff", root + sep + strings.Repeat("a", 4096)},
			ErrBadPath,
		},
		{"a caller's", digits, []string{"1", "0042"}, []string{"", "1a", "1\x00"}, ErrValue},
		{"a caller's that takes anything", anyText, []string{"-x", " "}, []string{"", "a\x00"}, ErrValue},
		{"a caller's with no check", NewKind("none", nil, nil), nil, []string{"a"}, ErrValue},
		{"the zero Kind", Kind{}, nil, []string{"a", oid}, ErrValue},
	} {
		for _, s := range c.takes {
			if v, err := c.k.Value(s); err != nil || v.String() != s || !v.ok(c.k) {
				t.Errorf("%s refuses %q: %v", c.kind, s, err)
			}
		}
		for _, s := range c.not {
			if v, err := c.k.Value(s); !errors.Is(err, c.err) || v != (Value{}) {
				t.Errorf("%s takes %q: %v, want %v and the zero Value", c.kind, s, err, c.err)
			}
		}
	}
}

// TestAValueIsCheckedAgainAtItsSlot: a value of a caller's kind whose check refuses it by the time
// it reaches its slot is refused there (ErrSlots), and git is not started.
//
// What it costs when this fails: a kind whose check reads state that changed (a list of allowed
// remotes) lets a value made before the change reach git.
func TestAValueIsCheckedAgainAtItsSlot(t *testing.T) {
	t.Parallel()
	allowed := true
	k := NewKind("remote", func(string) error {
		if !allowed {
			return errors.New("no longer allowed")
		}
		return nil
	}, nil)
	v := value(t, k, "origin")
	allowed = false
	path, log := logged(t)
	r := &runs{}
	g := newGit(t, path, r)
	verb := Verb{Name: "rev-parse", Args: []Arg{Word("rev-parse"), Slot(k)}, Max: maxStdout}
	if _, err := g.Run(t.Context(), t.TempDir(), verb, Input{}, v); !errors.Is(err, ErrSlots) {
		t.Errorf("a value its kind no longer takes: %v, want ErrSlots", err)
	}
	startedNothing(t, "a value checked again", log, r)
}
