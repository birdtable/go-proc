package proc

import (
	"fmt"
	"strings"
	"testing"
)

// TestAHeldProcessPrintsTheTreesImageQuoted: HeldProcess.String, which %v and %s print for an entry
// of Result.Held and for each entry of the whole, quotes the image as strconv.QuoteToASCII does. An
// image holding U+202E, which turns the rest of a line around, or a newline, which starts a line of
// the tree's own, prints each escaped; so does one holding a character strconv.Quote prints raw: a
// Cyrillic o (U+043E) for the Latin one, a Hangul filler (U+3164), a variation selector (U+FE00). A
// plain ASCII path prints as it reads; an image the cap cut short says so; an entry naming no
// process prints its zeros.
//
// What it costs when this fails: a caller that prints Held puts the tree's own text raw in its own
// message, where a file name the tree chose reads as another path, or as a line the caller never
// wrote.
func TestAHeldProcessPrintsTheTreesImageQuoted(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name string
		p    HeldProcess
		want string
	}{
		{"an image holding U+202E", HeldProcess{Pid: 400, Image: "C:\\work\\\u202Eexe.txt", Parent: 100, Why: HeldNotNamed}, `pid 400, parent 100, not-named, image "C:\\work\\\u202eexe.txt"`},
		{"an image holding a newline", HeldProcess{Pid: 400, Image: "C:\\work\\a\nproc: the run ended", Parent: 100, Why: HeldNotNamed}, `pid 400, parent 100, not-named, image "C:\\work\\a\nproc: the run ended"`},
		{"an image holding a Cyrillic o", HeldProcess{Pid: 400, Image: "C:\\Windows\\System32\\c\u043enhost.exe", Parent: 100, Why: HeldNotNamed}, `pid 400, parent 100, not-named, image "C:\\Windows\\System32\\c\u043enhost.exe"`},
		{"an image holding a Hangul filler", HeldProcess{Pid: 400, Image: "C:\\work\\a\u3164.exe", Parent: 100, Why: HeldNotNamed}, `pid 400, parent 100, not-named, image "C:\\work\\a\u3164.exe"`},
		{"an image holding a variation selector", HeldProcess{Pid: 400, Image: "C:\\work\\a\ufe00.exe", Parent: 100, Why: HeldNotNamed}, `pid 400, parent 100, not-named, image "C:\\work\\a\ufe00.exe"`},
		{"a plain ASCII path", HeldProcess{Pid: 400, Image: "C:\\Windows\\System32\\conhost.exe", Parent: 100, Why: HeldNotNamed}, `pid 400, parent 100, not-named, image "C:\\Windows\\System32\\conhost.exe"`},
		{"an image the cap cut short", HeldProcess{Pid: 400, Image: `C:\`, Parent: 100, Why: HeldNotNamed, Cut: true}, `pid 400, parent 100, not-named, image "C:\\", cut`},
		{"an entry naming no process", HeldProcess{Why: HeldUnread}, `pid 0, parent 0, unread, image ""`},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			for _, verb := range []string{"%v", "%s", "%+v"} {
				if got := fmt.Sprintf(verb, row.p); got != row.want {
					t.Errorf("%s printed %s, want %s", verb, got, row.want)
				}
			}
			held := []HeldProcess{row.p, {Why: HeldUnread}}
			if got, want := fmt.Sprint(held), "["+row.want+" pid 0, parent 0, unread, image \"\"]"; got != want {
				t.Errorf("Held printed %s, want %s", got, want)
			}
			if got := fmt.Sprintf("%+v", Result{Left: true, Held: held}); strings.ContainsAny(got, "\u202e\n\u043e\u3164\ufe00") {
				t.Errorf("a Result printed the image raw: %q", got)
			}
		})
	}
}
