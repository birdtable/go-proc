package service

import (
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/coreos/go-systemd/v22/unit"
)

// errNoTaskFile is Program on Windows.
var errNoTaskFile = fmt.Errorf("the package keeps no file of a task, which Task Scheduler keeps in its own store, so there is no stored file to read the program from: %w", errors.ErrUnsupported)

// Program is the program and its arguments as the stored file at the plan's path gives them, read
// back as the system reads them: on Linux the ExecStart= of the service named Name (app.service),
// read by go-systemd's unit reader and unquoted as systemd unquotes what Quote writes; on macOS the
// plist's ProgramArguments, or its Program followed by ProgramArguments after the first, as launchd
// runs them. A stored file that a Plan from Description would not hold is an error, never a guess:
// on Linux one with no ExecStart= or two, a program that is not an absolute path, a prefix (-, @,
// +, !, :) on it, a % or a $ that is not doubled, a single quote, a semicolon, an escape Quote does
// not write, or a line longer than go-systemd's reader takes; on macOS no ProgramArguments and no
// Program, two of either, a value that is not a string or an array of strings, or a program that is
// not an absolute path. A plan the tool would misread, or whose file is outside its scope's folders,
// is refused with ErrUsage, and one whose file is absent is an error that matches fs.ErrNotExist.
// On Windows it is an error that matches errors.ErrUnsupported: Task Scheduler keeps a task in its
// own store, and the package keeps no file of a task. It is ErrAbsent on a system with no tool.
func Program(p Plan) ([]string, error) {
	return program(here(), p)
}

func program(h host, p Plan) ([]string, error) {
	switch h.goos {
	case "windows":
		return nil, errNoTaskFile
	case "linux", "darwin":
	default:
		return nil, errAbsent
	}
	if h.err != nil {
		return nil, h.err
	}
	folders, err := h.scope(p.Scope, false)
	if err != nil {
		return nil, err
	}
	if err := p.checkFiles(h, folders); err != nil {
		return nil, err
	}
	file := p.Files[0].Path
	if h.goos == "linux" {
		if !strings.HasSuffix(p.Name, ".service") {
			return nil, refuse("the plan is %s, and Program reads the ExecStart= of a service", p.Name)
		}
		i := 0
		for i < len(p.Files) && filepath.Base(p.Files[i].Path) != p.Name {
			i++
		}
		if i == len(p.Files) {
			return nil, refuse("the plan %s has no file of that name", p.Name)
		}
		file = p.Files[i].Path
	}
	body, err := os.ReadFile(file) //nolint:gosec // G304: the file is the plan's, which checkFiles has held in its scope's folders
	if err != nil {
		return nil, fmt.Errorf("the stored file of %s could not be read: %w", p.Name, err)
	}
	var argv []string
	if h.goos == "linux" {
		argv, err = execStart(string(body))
	} else {
		argv, err = plistProgram(string(body))
	}
	if err != nil {
		return nil, fmt.Errorf("the stored file %s: %w", file, err)
	}
	return argv, nil
}

// execStart is the argv of a unit's one ExecStart= in [Service].
func execStart(body string) ([]string, error) {
	opts, err := unit.DeserializeOptions(strings.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("it could not be read as a unit: %w", err)
	}
	var lines []string
	for _, o := range opts {
		if o.Section == "Service" && o.Name == "ExecStart" {
			lines = append(lines, o.Value)
		}
	}
	if len(lines) != 1 {
		return nil, fmt.Errorf("its [Service] has %d ExecStart= lines, and a Description writes one", len(lines))
	}
	argv, err := unquoteLinux(lines[0])
	if err != nil {
		return nil, fmt.Errorf("its ExecStart= %q: %w", lines[0], err)
	}
	if !path.IsAbs(argv[0]) {
		return nil, fmt.Errorf("its program %q is not an absolute path", argv[0])
	}
	return argv, nil
}

// unquoteLinux is the words of a command line as systemd reads one Quote wrote: words one space
// apart, each bare or in double quotes, in which \\, \", \n and \r are escapes, and in either a %
// and a $ doubled. Anything else is an error.
func unquoteLinux(line string) ([]string, error) {
	var words []string
	for rest := line; ; {
		var word string
		var err error
		if strings.HasPrefix(rest, `"`) {
			word, rest, err = quotedWord(rest)
		} else {
			word, rest, err = bareWord(rest, len(words) == 0)
		}
		if err == nil {
			word, err = undouble(word)
		}
		if err != nil {
			return nil, err
		}
		words = append(words, word)
		if rest == "" {
			return words, nil
		}
		if rest[0] != ' ' || len(rest) == 1 {
			return nil, errors.New("its words are not one space apart")
		}
		rest = rest[1:]
	}
}

// quotedWord is the word in double quotes at the start of s, unescaped, and the rest of s after it.
func quotedWord(s string) (word, rest string, err error) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			return b.String(), s[i+1:], nil
		case c != '\\':
			b.WriteByte(c)
		case i+1 == len(s):
			return "", "", errors.New("it ends in a backslash")
		default:
			i++
			e, ok := map[byte]byte{'\\': '\\', '"': '"', 'n': '\n', 'r': '\r'}[s[i]]
			if !ok {
				return "", "", fmt.Errorf("it holds the escape \\%c, which Quote does not write", s[i])
			}
			b.WriteByte(e)
		}
	}
	return "", "", errors.New("a quote is not closed")
}

// bareWord is the word at the start of s up to a space, and the rest of s from it: one that is
// not empty and holds no tab, quote, backslash or semicolon, and, as the program (first), starts
// with none of systemd's prefixes.
func bareWord(s string, first bool) (word, rest string, err error) {
	end := strings.IndexByte(s, ' ')
	if end < 0 {
		end = len(s)
	}
	word, rest = s[:end], s[end:]
	switch {
	case word == "":
		return "", "", errors.New("it has an empty word, two spaces together or a space at an end")
	case strings.ContainsAny(word, "\t\"'\\;"):
		return "", "", fmt.Errorf("its word %q holds a tab, a quote, a backslash or a semicolon outside double quotes", word)
	case first && strings.ContainsAny(word[:1], "-@+!:"):
		return "", "", fmt.Errorf("its program %q has the prefix %q, which a Description does not write", word, word[:1])
	}
	return word, rest, nil
}

// undouble is word with each %% and $$ made one, and an error for a % or a $ that is not doubled,
// which systemd would read as a specifier or a variable.
func undouble(word string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(word); i++ {
		c := word[i]
		if c == '%' || c == '$' {
			if i+1 == len(word) || word[i+1] != c {
				return "", fmt.Errorf("it holds a %c that is not doubled, which systemd reads as a specifier or a variable", c)
			}
			i++
		}
		b.WriteByte(c)
	}
	return b.String(), nil
}

// plistProgram is the argv launchd runs from a plist's top dict: ProgramArguments, or Program
// followed by ProgramArguments after its first.
func plistProgram(body string) ([]string, error) {
	var r programReader
	err := walkPlist(body, &r.open, r.start)
	switch {
	case err != nil:
		return nil, err
	case r.next != "":
		return nil, fmt.Errorf("its %s has no value", r.next)
	case len(r.program) > 1 || len(r.args) > 1:
		return nil, fmt.Errorf("its top dict has %d Programs and %d ProgramArguments, and launchd takes one of each", len(r.program), len(r.args))
	case len(r.program) == 0 && len(r.args) == 0:
		return nil, errors.New("its top dict has neither Program nor ProgramArguments")
	case len(r.args) == 1 && len(r.args[0]) == 0:
		return nil, errors.New("its ProgramArguments is empty")
	}
	var argv []string
	switch {
	case len(r.program) == 0:
		argv = r.args[0]
	case len(r.args) == 0:
		argv = r.program
	default:
		argv = append(r.program, r.args[0][1:]...)
	}
	if !path.IsAbs(argv[0]) {
		return nil, fmt.Errorf("its program %q is not an absolute path", argv[0])
	}
	return argv, nil
}

// programReader is what plistProgram has read so far.
type programReader struct {
	open    []string   // the names of the elements open, below the top dict's
	program []string   // each Program of the top dict
	args    [][]string // each ProgramArguments of the top dict
	next    string     // the last key of the top dict, when it is Program or ProgramArguments and its value is next
}

// start reads an element that begins: one in the top dict whole, as a key or a value, and any other
// as one more open.
func (r *programReader) start(d *xml.Decoder, tok xml.StartElement) error {
	if len(r.open) != 2 || r.open[0] != "plist" || r.open[1] != "dict" {
		r.open = append(r.open, tok.Name.Local)
		return nil
	}
	next := r.next
	r.next = ""
	switch {
	case next == "ProgramArguments" && tok.Name.Local != "array",
		next == "Program" && tok.Name.Local != "string":
		return fmt.Errorf("its %s is a %s", next, tok.Name.Local)
	case next == "ProgramArguments":
		var array struct {
			Strings []string `xml:"string"`
			Other   []struct {
				XMLName xml.Name
			} `xml:",any"`
		}
		if err := d.DecodeElement(&array, &tok); err != nil {
			return fmt.Errorf("it could not be read as XML: %w", err)
		}
		if len(array.Other) > 0 {
			return fmt.Errorf("its ProgramArguments holds a %s, not a string", array.Other[0].XMLName.Local)
		}
		r.args = append(r.args, array.Strings)
		return nil
	}
	var text string
	if err := d.DecodeElement(&text, &tok); err != nil {
		return fmt.Errorf("it could not be read as XML: %w", err)
	}
	switch {
	case next == "Program":
		r.program = append(r.program, text)
	case tok.Name.Local == "key" && (text == "Program" || text == "ProgramArguments"):
		r.next = text
	}
	return nil
}
