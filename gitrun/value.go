package gitrun

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// builtin names one of gitrun's own kinds; 0 is a caller's kind.
type builtin int

const (
	kindRev builtin = iota + 1
	kindOID
	kindPath
	kindTag
)

// custom is a caller's kind: its name, for an error, its check, and how a value is written at its
// slot. Each NewKind makes a new one, so two kinds of one name are still two kinds.
type custom struct {
	name   string
	check  func(string) error
	render func(string) string
}

// Kind is what a slot of a verb takes: one of gitrun's own (Rev, OID, Path, TagName) or a caller's
// (NewKind). A value enters an argv only at a slot of its own Kind, checked by that Kind when it is
// made and again at the slot. The zero Kind is no kind: every value of it is refused.
type Kind struct {
	builtin builtin
	custom  *custom
}

// Rev is the kind of a revision a caller names: 1 to 255 bytes of printable ASCII, no space, not
// starting with - or / or ., and none of what makes a name more than a name: .., @{, //, /., a
// backslash, ~ ^ : ? * [, or an end in /, . or .lock. A tag, a branch and a full object name pass.
func Rev() Kind { return Kind{builtin: kindRev} }

// OID is the kind of an object name: 40 or 64 lower-case hexadecimal digits, SHA-1's or SHA-256's.
func OID() Kind { return Kind{builtin: kindOID} }

// Path is the kind of a path on this system: absolute and clean, UTF-8, at most 4096 bytes, and no
// control character, which an argv or a configuration value would carry as more than a name.
func Path() Kind { return Kind{builtin: kindPath} }

// TagName is the kind of the name of one tag: a Rev that is not HEAD or @ and does not start with
// refs/, so it names a tag and never a ref of another kind.
func TagName() Kind { return Kind{builtin: kindTag} }

// NewKind is a kind of the caller's own, named name in an error. check refuses a text that is not
// of the kind; a nil check refuses every text. Whatever check says, a text that is empty or holds a
// NUL is refused, as no argument can hold one. render is the text a checked value is written as at
// its slot, as a refspec is written from a tag's name; nil writes it as it is. What render writes is
// held at the slot as the value is (Verb says how). Each call makes a kind of its own: a value of
// one is refused at a slot of another, the same name and check included.
func NewKind(name string, check func(string) error, render func(string) string) Kind {
	return Kind{custom: &custom{name: name, check: check, render: render}}
}

// written is the text v is written as at a slot: its kind's render of it, or the text as it is.
func (v Value) written() string {
	if c := v.kind.custom; c != nil && c.render != nil {
		return c.render(v.text)
	}
	return v.text
}

// Value is a text checked by its Kind, the only form in which a text enters an argv. Make it with
// Kind.Value. The zero Value is refused at every slot.
type Value struct {
	kind Kind
	text string
}

// String is the text, as checked.
func (v Value) String() string { return v.text }

// Value checks s by k and gives it as a Value of k. A text k refuses is ErrBadRev for Rev and
// TagName, ErrBadPath for Path, and ErrValue for OID and a caller's kind.
func (k Kind) Value(s string) (Value, error) {
	if err := k.check(s); err != nil {
		return Value{}, err
	}
	return Value{kind: k, text: s}, nil
}

// ok is whether v is a value of k that k still passes: run checks each value again at its slot.
func (v Value) ok(k Kind) bool {
	return v.kind == k && k.check(v.text) == nil
}

// check is k's rule for s.
func (k Kind) check(s string) error {
	switch {
	case k.builtin == kindRev:
		return checkRev(s)
	case k.builtin == kindOID:
		return checkOID(s)
	case k.builtin == kindPath:
		return checkPath(s)
	case k.builtin == kindTag:
		return checkTag(s)
	case k.custom == nil:
		return fmt.Errorf("%w: the zero Kind takes no value", errValue)
	case s == "" || strings.IndexByte(s, 0) >= 0:
		return fmt.Errorf("%w: %s: %q is empty or holds a NUL", errValue, k.custom.name, clip(s))
	case k.custom.check == nil:
		return fmt.Errorf("%w: %s has no check, so it takes no value", errValue, k.custom.name)
	}
	if err := k.custom.check(s); err != nil {
		return fmt.Errorf("%w: %s: %w", errValue, k.custom.name, err)
	}
	return nil
}

// maxRev is the longest revision gitrun runs.
const maxRev = 255

func checkRev(s string) error {
	if s == "" || len(s) > maxRev {
		return fmt.Errorf("%w: %d bytes", errBadRev, len(s))
	}
	for i := range len(s) {
		if c := s[i]; c <= ' ' || c >= 0x7f || strings.IndexByte(`\~^:?*[`, c) >= 0 {
			return fmt.Errorf("%w: %q holds %q", errBadRev, s, c)
		}
	}
	switch {
	case strings.HasPrefix(s, "-"), strings.HasPrefix(s, "/"), strings.HasPrefix(s, "."):
		return fmt.Errorf("%w: %q starts with %q", errBadRev, s, s[0])
	case strings.Contains(s, ".."), strings.Contains(s, "@{"), strings.Contains(s, "//"), strings.Contains(s, "/."):
		return fmt.Errorf("%w: %q", errBadRev, s)
	case strings.HasSuffix(s, "/"), strings.HasSuffix(s, "."), strings.HasSuffix(s, ".lock"):
		return fmt.Errorf("%w: %q ends as no name does", errBadRev, s)
	}
	return nil
}

func checkOID(s string) error {
	if len(s) != 40 && len(s) != 64 {
		return fmt.Errorf("%w: %q is no object name: %d digits", errValue, clip(s), len(s))
	}
	for i := range len(s) {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return fmt.Errorf("%w: %q is no object name", errValue, clip(s))
		}
	}
	return nil
}

func checkPath(s string) error {
	if s == "" || len(s) > 4096 || !utf8.ValidString(s) || !filepath.IsAbs(s) || filepath.Clean(s) != s {
		return fmt.Errorf("%w: %q is not an absolute, clean path", errBadPath, clip(s))
	}
	if strings.ContainsFunc(s, unicode.IsControl) {
		return fmt.Errorf("%w: %q holds a control character", errBadPath, clip(s))
	}
	return nil
}

func checkTag(s string) error {
	if err := checkRev(s); err != nil {
		return err
	}
	if s == "HEAD" || s == "@" || strings.HasPrefix(s, "refs/") {
		return fmt.Errorf("%w: %q is no tag name", errBadRev, s)
	}
	return nil
}

// clip is at most 40 bytes of s, for an error, which quotes it.
func clip(s string) string {
	if len(s) > 40 {
		return s[:40]
	}
	return s
}
