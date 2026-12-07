package service

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestProgramRefusesAStoredFileAPlanWouldNotWrite: Program is an error, never an argv, for a stored
// unit with no ExecStart= or two, a % or a $ not doubled, a single quote, a prefix on the program,
// a relative program, an escape Quote does not write, a quote not closed or two spaces together; for
// a stored plist with neither ProgramArguments nor Program, two of either, a ProgramArguments that
// is not an array of strings, an empty one, or a relative program; and for an absent file, one that
// matches fs.ErrNotExist. A plist's Program alone is the argv, and Program with ProgramArguments is
// Program and the arguments after the first, as launchd runs them. A plan outside its scope's folders
// or that is not a service on Linux is ErrUsage; on Windows Program matches errors.ErrUnsupported,
// and on a system with no tool it is ErrAbsent.
//
// What it costs when this fails: skein reads from a unit it did not write a program the system would
// run otherwise, and acts on that guess.
func TestProgramRefusesAStoredFileAPlanWouldNotWrite(t *testing.T) {
	t.Parallel()
	unit := func(lines string) string { return "[Service]\n" + lines + "Restart=no\n" }
	plistOf := func(keys string) string {
		return "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<plist version=\"1.0\"><dict>\n<key>Label</key><string>com.example.app</string>\n" + keys + "</dict></plist>\n"
	}
	rows := []struct {
		goos, body string
		want       []string // nil: an error
	}{
		{"linux", unit("ExecStart=/usr/bin/app \"a b\" 50%% $$X\n"), []string{"/usr/bin/app", "a b", "50%", "$X"}},
		{"linux", unit(""), nil},
		{"linux", unit("ExecStart=/usr/bin/app\nExecStart=/usr/bin/other\n"), nil},
		{"linux", unit("ExecStart=/usr/bin/app 50%\n"), nil},
		{"linux", unit("ExecStart=/usr/bin/app $HOME\n"), nil},
		{"linux", unit("ExecStart=/usr/bin/app 'a b'\n"), nil},
		{"linux", unit("ExecStart=-/usr/bin/app\n"), nil},
		{"linux", unit("ExecStart=app\n"), nil},
		{"linux", unit("ExecStart=/usr/bin/app \"a\\tb\"\n"), nil},
		{"linux", unit("ExecStart=/usr/bin/app \"a b\n"), nil},
		{"linux", unit("ExecStart=/usr/bin/app  a\n"), nil},
		{"linux", unit("ExecStart=/usr/bin/app a;b\n"), nil},
		{"linux", "[Unit]\nExecStart=/usr/bin/app\n", nil},
		{"darwin", plistOf("<key>ProgramArguments</key><array><string>/usr/bin/app</string><string>a</string></array>\n"), []string{"/usr/bin/app", "a"}},
		{"darwin", plistOf("<key>Program</key><string>/usr/bin/app</string>\n"), []string{"/usr/bin/app"}},
		{"darwin", plistOf("<key>Program</key><string>/usr/bin/app</string>\n<key>ProgramArguments</key><array><string>app</string><string>a</string></array>\n"), []string{"/usr/bin/app", "a"}},
		{"darwin", plistOf(""), nil},
		{"darwin", plistOf("<key>ProgramArguments</key><array><string>/usr/bin/app</string></array>\n<key>ProgramArguments</key><array><string>/usr/bin/app</string></array>\n"), nil},
		{"darwin", plistOf("<key>Program</key><string>/usr/bin/app</string>\n<key>Program</key><string>/usr/bin/app</string>\n"), nil},
		{"darwin", plistOf("<key>ProgramArguments</key><array><string>/usr/bin/app</string><integer>1</integer></array>\n"), nil},
		{"darwin", plistOf("<key>ProgramArguments</key><string>/usr/bin/app</string>\n"), nil},
		{"darwin", plistOf("<key>ProgramArguments</key><array></array>\n"), nil},
		{"darwin", plistOf("<key>ProgramArguments</key><array><string>app</string></array>\n"), nil},
		{"darwin", plistOf("<key>Program</key><array><string>/usr/bin/app</string></array>\n"), nil},
	}
	for _, r := range rows {
		dir := t.TempDir()
		h := hostOf(r.goos, dir)
		p := plans(dir)[r.goos]
		if r.goos == "linux" {
			p = Plan{Name: "app.service", Files: p.Files[:1]}
		}
		if err := os.WriteFile(p.Files[0].Path, []byte(r.body), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := program(h, p)
		switch {
		case r.want == nil && (err == nil || got != nil):
			t.Errorf("%s, Program of\n%s\nreads %q, %v; want an error", r.goos, r.body, got, err)
		case r.want != nil && (err != nil || !slices.Equal(got, r.want)):
			t.Errorf("%s, Program of\n%s\nreads %q, %v; want %q", r.goos, r.body, got, err, r.want)
		}
	}
	for _, goos := range []string{"linux", "darwin"} {
		dir := t.TempDir()
		p := plans(dir)[goos]
		if goos == "linux" {
			p = Plan{Name: "app.service", Files: p.Files[:1]}
		}
		if _, err := program(hostOf(goos, dir), p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s, an absent file: %v, want fs.ErrNotExist", goos, err)
		}
		if _, err := program(hostOf(goos, t.TempDir()), p); !errors.Is(err, ErrUsage) {
			t.Errorf("%s, a file outside the folders: %v, want ErrUsage", goos, err)
		}
	}
	dir := t.TempDir()
	if _, err := program(hostOf("linux", dir), plans(dir)["linux"]); !errors.Is(err, ErrUsage) {
		t.Errorf("linux, a timer: %v, want ErrUsage", err)
	}
	if _, err := program(hostOf("windows"), plans("")["windows"]); !errors.Is(err, errors.ErrUnsupported) || errors.Is(err, ErrAbsent) {
		t.Errorf("windows: %v, want errors.ErrUnsupported and not ErrAbsent", err)
	}
	if _, err := program(host{goos: "plan9"}, Plan{Name: "app", Files: []File{{Path: filepath.Join(dir, "app")}}}); !errors.Is(err, ErrAbsent) {
		t.Errorf("plan9: %v, want ErrAbsent", err)
	}
}
