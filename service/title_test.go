package service

import (
	"encoding/xml"
	"errors"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// oddTitle is a title with what a unit or a task's XML could read as something else: a specifier, a
// variable, both quotes, an escape, markup, a letter outside ASCII and a full-width ampersand.
const oddTitle = `Zoë's "app", 5%n of $HOME a\nb <c> & d ＆ e`

// programOn is a program's absolute path on goos.
func programOn(goos string) string {
	if goos == "windows" {
		return `C:\app.exe`
	}
	return "/usr/bin/app"
}

// elementsOf are the names of an XML text's elements, in the order they begin, and the text of each
// Description among them.
func elementsOf(t *testing.T, body string) (names, titles []string) {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(body))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return names, titles
		}
		if err != nil {
			t.Fatalf("the XML\n%s\nis not read back: %v", body, err)
		}
		e, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		names = append(names, e.Name.Local)
		if e.Name.Local == "Description" {
			var text string
			if err := d.DecodeElement(&text, &e); err != nil {
				t.Fatalf("the Description in\n%s\nis not read back: %v", body, err)
			}
			titles = append(titles, text)
		}
	}
}

// TestATitleIsWrittenWhereItsSystemShowsIt: a description's Title is, on Linux, the Description= of a
// [Unit] section put before the unit's others, with its % doubled and all else as it is, and on
// Windows the task's RegistrationInfo/Description, escaped as XML, after the SecurityDescriptor of a
// System task; on macOS the plist is the same bytes with it and without. The same description with no
// Title is exactly the body it was before the field was there. That is so in each scope. The task's is
// read back as the title by an XML reader, and Program reads the argv of a unit and a plist with a
// Title.
//
// What it costs when this fails: a person sees another text for the service than its program gave it,
// or an update of the package changes the unit of every service that has no title, so the next Install
// writes each again.
func TestATitleIsWrittenWhereItsSystemShowsIt(t *testing.T) {
	t.Parallel()
	const (
		job      = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<plist version=\"1.0\"><dict>\n<key>Label</key><string>app</string>\n<key>ProgramArguments</key><array><string>/usr/bin/app</string></array>\n<key>RunAtLoad</key><true/>\n</dict></plist>\n"
		head     = "<?xml version=\"1.0\" encoding=\"UTF-16\"?>\n<Task version=\"1.2\" xmlns=\"http://schemas.microsoft.com/windows/2004/02/mit/task\">\n"
		settings = "<Settings><Enabled>true</Enabled><ExecutionTimeLimit>PT0S</ExecutionTimeLimit><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy></Settings>\n"
		exec     = "<Exec><Command>C:\\app.exe</Command></Exec></Actions>\n</Task>\n"
		atLogon  = "<Triggers><LogonTrigger><Enabled>true</Enabled></LogonTrigger></Triggers>\n" + settings + "<Actions>" + exec
		atBoot   = "<Triggers><BootTrigger><Enabled>true</Enabled></BootTrigger></Triggers>\n<Principals><Principal id=\"Author\"><UserId>S-1-5-18</UserId><LogonType>ServiceAccount</LogonType></Principal></Principals>\n" + settings + "<Actions Context=\"Author\">" + exec
		sd       = "<SecurityDescriptor>D:P(A;;FA;;;BA)(A;;FA;;;SY)</SecurityDescriptor>"
		inUnit   = "[Unit]\nDescription=Zoë's \"app\", 5%%n of $HOME a\\nb <c> & d ＆ e\n\n"
		inTask   = "<Description>Zoë&#39;s &#34;app&#34;, 5%n of $HOME a\\nb &lt;c&gt; &amp; d ＆ e</Description>"
		unitBody = "[Service]\nExecStart=/usr/bin/app\nRestart=no\n\n[Install]\nWantedBy="
	)
	for _, r := range []struct {
		goos          string
		scope         Scope
		plain, titled string
	}{
		{"linux", User, unitBody + "default.target\n", inUnit + unitBody + "default.target\n"},
		{"linux", System, unitBody + "multi-user.target\n", inUnit + unitBody + "multi-user.target\n"},
		{"darwin", User, job, job},
		{"darwin", System, job, job},
		{"windows", User, head + atLogon, head + "<RegistrationInfo>" + inTask + "</RegistrationInfo>\n" + atLogon},
		{"windows", System, head + "<RegistrationInfo>" + sd + "</RegistrationInfo>\n" + atBoot, head + "<RegistrationInfo>" + sd + inTask + "</RegistrationInfo>\n" + atBoot},
	} {
		h := systemHost(r.goos, t.TempDir(), t.TempDir(), true)
		d := Description{Name: "app", Scope: r.scope, Argv: []string{programOn(r.goos)}}
		if p, err := render(h, d); err != nil || len(p.Files) != 1 || p.Files[0].Body != r.plain {
			t.Errorf("%s, scope %d, no title renders\n%+v, %v\nwant the body\n%s", r.goos, r.scope, p, err, r.plain)
		}
		d.Title = oddTitle
		p, err := render(h, d)
		if err != nil || len(p.Files) != 1 || p.Files[0].Body != r.titled {
			t.Errorf("%s, scope %d, the title %q renders\n%+v, %v\nwant the body\n%s", r.goos, r.scope, d.Title, p, err, r.titled)
			continue
		}
		if r.goos == "windows" {
			if _, got := elementsOf(t, p.Files[0].Body); !slices.Equal(got, []string{d.Title}) {
				t.Errorf("scope %d: the task's Description reads back %q, want the title %q", r.scope, got, d.Title)
			}
			continue
		}
		if _, err := write(p.Files); err != nil {
			t.Fatal(err)
		}
		if argv, err := program(h, p); err != nil || !slices.Equal(argv, d.Argv) {
			t.Errorf("%s, scope %d: Program of the titled plan reads %q, %v; want %q", r.goos, r.scope, argv, err, d.Argv)
		}
	}
}

// TestATitleThatIsNotOneLineOfTextIsRefusedOnEverySystem: on Linux, macOS and Windows alike a Title
// with a line end, a carriage return, a NUL, a tab or another control character, with bytes that are
// not UTF-8, with a Unicode noncharacter, with whitespace at its start or end, with a backslash at its
// end or with $(@ in it is refused with ErrUsage. So is one of 2036 bytes, each % counted twice, while
// one of 2035 renders, and is the longest whose unit Program reads.
//
// What it costs when this fails: a title given by a person or a file adds a setting to a unit, as the
// account it runs as, or joins the next line to itself; Task Scheduler shows a DLL's text for one; a
// title is dropped or changed with no word; or one description is taken on a Mac and refused on a
// server.
func TestATitleThatIsNotOneLineOfTextIsRefusedOnEverySystem(t *testing.T) {
	t.Parallel()
	refused := map[string]string{
		"a line end and a setting":      "app\nUser=root",
		"a carriage return":             "app\rUser=root",
		"a NUL":                         "app\x00",
		"a tab":                         "a\tb",
		"a DEL":                         "a\x7fb",
		"a C1 control":                  "a\u0085b",
		"bytes not UTF-8":               "a\xffb",
		"a surrogate's bytes":           "a\xed\xa0\x80b",
		"U+FFFE":                        "a\ufffeb",
		"U+FFFF":                        "a\uffffb",
		"U+FDD0":                        "a\ufdd0b",
		"U+1FFFE":                       "a\U0001fffeb",
		"a space at its start":          " app",
		"a space at its end":            "app ",
		"a no-break space at its end":   "app\u00a0",
		"a space alone":                 " ",
		"a backslash at its end":        `app\`,
		"a text in a DLL":               `$(@ C:\a.dll, 1)`,
		"a text in a DLL after another": "app $(@a.dll,1)",
		"2036 bytes":                    strings.Repeat("a", 2036),
		"2036 bytes with each % twice":  strings.Repeat("%", 1018),
	}
	for _, goos := range []string{"linux", "darwin", "windows"} {
		h := hostOf(goos, t.TempDir())
		d := Description{Name: "app", Argv: []string{programOn(goos)}}
		for what, title := range refused {
			d.Title = title
			if p, err := render(h, d); !errors.Is(err, ErrUsage) || len(p.Files) != 0 {
				t.Errorf("%s, %s: %+v, %v; want ErrUsage and no plan", goos, what, p, err)
			}
		}
		for _, title := range []string{"a  b", `\a`, "$(HOME) @", "\u65e5\u672c \U0001f426", strings.Repeat("%", 1017) + "a", strings.Repeat("a", 2035)} {
			d.Title = title
			p, err := render(h, d)
			if err != nil {
				t.Errorf("%s, the title %.40q of %d bytes: %v", goos, title, len(title), err)
				continue
			}
			if goos != "linux" {
				continue
			}
			if _, err := write(p.Files); err != nil {
				t.Fatal(err)
			}
			if argv, err := program(h, p); err != nil || !slices.Equal(argv, d.Argv) {
				t.Errorf("Program of the unit with the title %.40q of %d bytes reads %q, %v; want %q", title, len(title), argv, err, d.Argv)
			}
		}
		if goos != "linux" {
			continue
		}
		// The last title was the longest taken: a unit with one byte more is one Program cannot read.
		p, err := render(h, d)
		if err != nil {
			t.Fatal(err)
		}
		p.Files[0].Body = strings.Replace(p.Files[0].Body, "Description=", "Description=a", 1)
		if _, err := write(p.Files); err != nil {
			t.Fatal(err)
		}
		if argv, err := program(h, p); err == nil {
			t.Errorf("Program reads %q from a unit whose title is a byte longer than Plan takes, want an error", argv)
		}
	}
}

// TestATitleAddsNoLineKeyOrElement: a Title that spells a section and a setting, or the end of its own
// element and others after it, adds to the unit one setting, [Unit]'s Description=, and to the task one
// element, Description, with its RegistrationInfo where the task had none: every other setting and
// element is the one the same description has with no Title.
//
// What it costs when this fails: whoever gives a service its title chooses the program it runs or the
// account it runs as.
func TestATitleAddsNoLineKeyOrElement(t *testing.T) {
	t.Parallel()
	for _, title := range []string{
		"[Service] ExecStart=/bin/sh User=root",
		`"; ExecStart=/bin/sh #`,
		"</Description></RegistrationInfo><Actions><Exec><Command>cmd.exe</Command></Exec></Actions>",
		"]]> <!-- &lt; <![CDATA[ <?x",
	} {
		for _, scope := range []Scope{User, System} {
			body := func(goos, title string) string {
				t.Helper()
				p, err := render(systemHost(goos, t.TempDir(), t.TempDir(), true), Description{Name: "app", Title: title, Scope: scope, Argv: []string{programOn(goos)}})
				if err != nil {
					t.Fatalf("%s, the title %q: %v", goos, title, err)
				}
				return p.Files[0].Body
			}
			plain, titled := body("linux", ""), body("linux", title)
			want := unitValues(t, plain)
			want["Unit.Description"] = []string{title}
			if got := unitValues(t, titled); !reflect.DeepEqual(got, want) || strings.Count(titled, "\n") != strings.Count(plain, "\n")+3 {
				t.Errorf("scope %d, the unit with the title %q holds %q, want %q in three lines more than with none:\n%s", scope, title, got, want, titled)
			}
			elements, _ := elementsOf(t, body("windows", ""))
			if scope == User {
				elements = slices.Insert(elements, 1, "RegistrationInfo", "Description") // after Task
			} else {
				elements = slices.Insert(elements, 3, "Description") // after RegistrationInfo's SecurityDescriptor
			}
			if got, titles := elementsOf(t, body("windows", title)); !slices.Equal(got, elements) || !slices.Equal(titles, []string{title}) {
				t.Errorf("scope %d, the task with the title %q holds %q and the titles %q, want %q", scope, title, got, titles, elements)
			}
		}
	}
}

// TestAChangedTitleLeavesTheSocketUnitAsItWasAndStopsNothing: on the fake systemd, a service with a
// socket is installed, and installed again with a Title added, and again with it changed: each time
// the service's file is the new one, its socket unit's is the bytes it was, with no title in it, and
// what runs is the reload, the one enable --now and the questions, no stop and no restart.
//
// What it costs when this fails: giving a service another title ends the program that runs, and the
// connections it holds, since Install stops what runs for a socket unit whose file changed.
func TestAChangedTitleLeavesTheSocketUnitAsItWasAndStopsNothing(t *testing.T) {
	t.Parallel()
	ctl := func(args ...string) []string { return append([]string{"systemctl", "--user"}, args...) }
	show := func(u string) []string { return ctl("show", "-p", "LoadState,UnitFileState,ActiveState", u) }
	want := [][]string{ctl("daemon-reload"), ctl("enable", "--now", "app.service", "app.socket"), show("app.service"), show("app.socket")}
	h, sys, socketFile := hostOf("linux", t.TempDir()), &system{goos: "linux"}, ""
	for _, title := range []string{"", "One title", "Another title"} {
		p, err := render(h, Description{Name: "app", Title: title, Argv: []string{"/usr/bin/app"}, Sockets: []string{"/run/app.sock"}})
		if err != nil || len(p.Files) != 2 {
			t.Fatalf("the plan with the title %q: %+v, %v", title, p, err)
		}
		if socketFile == "" {
			sys.files, socketFile = []string{p.Files[0].Path, p.Files[1].Path}, p.Files[1].Body
		}
		sys.ran = nil
		if err := install(t.Context(), h, p, sys.run); err != nil {
			t.Fatalf("the install with the title %q: %v", title, err)
		}
		if !reflect.DeepEqual(sys.ran, want) {
			t.Errorf("the install with the title %q ran %q, want %q", title, sys.ran, want)
		}
		if b, err := os.ReadFile(p.Files[0].Path); err != nil || strings.Join(unitValues(t, string(b))["Unit.Description"], "\n") != title {
			t.Errorf("after the install with the title %q the service's file is %q, %v", title, b, err)
		}
		if b, err := os.ReadFile(p.Files[1].Path); err != nil || string(b) != socketFile || strings.Contains(socketFile, "Description=") {
			t.Errorf("after the install with the title %q the socket unit's file is %q, %v; want it as it was, %q", title, b, err, socketFile)
		}
	}
}
