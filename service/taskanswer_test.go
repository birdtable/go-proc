package service

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

// printed is a task as schtasks /query /xml prints one, its one trigger on or off, with description
// and arguments as the text of those two elements, not escaped.
func printed(on bool, description, arguments string) string {
	enabled := "false"
	if on {
		enabled = "true"
	}
	return "<?xml version=\"1.0\" encoding=\"UTF-16\"?>\r\r\n" +
		"<Task version=\"1.2\" xmlns=\"http://schemas.microsoft.com/windows/2004/02/mit/task\">\r\r\n" +
		"  <RegistrationInfo>\r\r\n    <Date>2026-12-31T00:00:00</Date>\r\r\n    <Author>PC\\user</Author>\r\r\n    <Description>" + description + "</Description>\r\r\n    <URI>\\app</URI>\r\r\n  </RegistrationInfo>\r\r\n" +
		"  <Principals>\r\r\n    <Principal id=\"Author\">\r\r\n      <UserId>S-1-5-18</UserId>\r\r\n    </Principal>\r\r\n  </Principals>\r\r\n" +
		"  <Settings>\r\r\n    <Enabled>true</Enabled>\r\r\n    <IdleSettings>\r\r\n      <StopOnIdleEnd>true</StopOnIdleEnd>\r\r\n    </IdleSettings>\r\r\n  </Settings>\r\r\n" +
		"  <Triggers>\r\r\n    <LogonTrigger>\r\r\n      <Enabled>" + enabled + "</Enabled>\r\r\n    </LogonTrigger>\r\r\n  </Triggers>\r\r\n" +
		"  <Actions Context=\"Author\">\r\r\n    <Exec>\r\r\n      <Command>app.exe</Command>\r\r\n      <Arguments>" + arguments + "</Arguments>\r\r\n    </Exec>\r\r\n  </Actions>\r\r\n</Task>\r\r\n"
}

// TestATasksAnswerIsReadToItsEndInTheSchemasFormAlone: readTask gives an error, and no state, for an
// answer with anything but whitespace after the root's end; with a child of the Task that is there
// twice or that the task schema does not have; with one of the schema's six names anywhere but directly
// under the Task, whatever its namespace; with a <! or, after its declaration, a <?; with a second
// Enabled in Settings or in a trigger; with a < that begins no element, or a reference XML does not
// know; or with no Task. Each error says the console's code page may have changed the text.
//
// What it costs when this fails: Query says of a task that starts nothing that it is enabled, and a
// caller believes its program will run at the next login.
func TestATasksAnswerIsReadToItsEndInTheSchemasFormAlone(t *testing.T) {
	t.Parallel()
	const (
		info    = "x</Description></RegistrationInfo>"
		on      = "<Triggers><LogonTrigger/></Triggers>"
		args    = "x</Arguments></Exec></Actions>"
		actions = "<Actions><Exec><Arguments>"
	)
	for _, r := range []struct{ claim, out, says string }{
		{"an end tag after the root's end", printed(false, info+on+"</Task>", ""), "could not be read as XML"},
		{"an element after the root's end", printed(false, info+on+"</Task><Description>", ""), "Description follows the end"},
		{"a second Task", printed(false, "x", args+"</Task><Task>"+actions), "Task follows the end"},
		{"text after the root's end", printed(false, "x", "") + "x", "text follows the end"},
		{"text after a root that ends early", printed(false, info+on+"</Task>x", ""), "text follows the end"},
		{"RegistrationInfo twice", printed(false, info+on+"<RegistrationInfo><Description>", ""), "holds RegistrationInfo twice"},
		{"Triggers twice", printed(false, "x", args+on+actions), "holds Triggers twice"},
		{"Actions twice", printed(false, "x", args+actions), "holds Actions twice"},
		{"a child the schema does not have", printed(false, info+on+"<Other>", args+"</Other>"+actions), "the element Other"},
		{"a child in another case", printed(false, "x", args+"<triggers/>"+actions), "the element triggers"},
		{"a part inside Data", printed(false, info+on+"<Data><RegistrationInfo><Description>", args+"</Data>"+actions), "RegistrationInfo in Task/Data"},
		{"a part inside Data, in another namespace", printed(false, info+on+"<Data><RegistrationInfo xmlns=\"u\"><Description>", args+"</Data>"+actions), "RegistrationInfo in Task/Data"},
		{"a part inside RegistrationInfo", printed(false, "x</Description><RegistrationInfo><Description>", args+"</RegistrationInfo>"+actions), "RegistrationInfo in Task/RegistrationInfo"},
		{"a comment", printed(false, info+on+"<!--", "-->"+actions), "<!"},
		{"a CDATA section", printed(false, info+on+"<Data><![CDATA[", "]]></Data>"+actions), "<!"},
		{"a directive", printed(false, "<!DOCTYPE Task>", ""), "<!"},
		{"a processing instruction", printed(false, info+on+"<?x ", "?>"+actions), "<?"},
		{"a second declaration", printed(false, "<?xml version=\"1.0\"?>", ""), "<?"},
		{"a < in an attribute", printed(false, info+on+"<Data a=\"", "\"/>"+actions), "could not be read as XML"},
		{"a < that begins no element", printed(true, "a < b", ""), "could not be read as XML"},
		{"a reference XML does not know", printed(true, "a &b; c", ""), "could not be read as XML"},
		{"an answer cut short", strings.TrimSuffix(printed(true, "x", ""), "</Task>\r\r\n"), "could not be read as XML"},
		{"Enabled twice in Settings", "<Task><Settings><Enabled>false</Enabled><Enabled>true</Enabled></Settings></Task>", "Enabled twice in Task/Settings"},
		{"Enabled twice in a trigger", "<Task><Triggers><LogonTrigger><Enabled>false</Enabled><Enabled>true</Enabled></LogonTrigger></Triggers></Task>", "Enabled twice in Task/Triggers/LogonTrigger"},
		{"a root that is not a Task", "<Tasks>" + on + "</Tasks>", "the element Tasks, not a Task"},
		{"no element", "<?xml version=\"1.0\"?>", "no element"},
		{"a declaration that does not end", "<?xml version=\"1.0\"", "no element"},
	} {
		st, err := readTask([]byte(r.out))
		if err == nil || st != (State{}) {
			t.Errorf("%s: %+v, %v; want an error and no state", r.claim, st, err)
			continue
		}
		if !strings.Contains(err.Error(), r.says) || !strings.Contains(err.Error(), "code page") {
			t.Errorf("%s: %v; want an error that says %q and names the code page", r.claim, err, r.says)
		}
	}
}

// TestATaskAsTaskSchedulerPrintsItIsReadAsItsTriggersSay: a task with what Task Scheduler adds to it is
// enabled with its trigger on and not with it off, in UTF-8 and in UTF-16 with its byte order mark,
// also with an & that begins no reference in its description and its arguments, which is text, with
// the references XML knows, with markup escaped, with bytes that are not UTF-8, and with a ComHandler
// that has the schema's own Data.
//
// What it costs when this fails: Query, and Install after it has registered the task, is an error for
// a task with an ordinary text in it.
func TestATaskAsTaskSchedulerPrintsItIsReadAsItsTriggersSay(t *testing.T) {
	t.Parallel()
	for _, r := range []struct{ claim, description, arguments string }{
		{"no text", "", ""},
		{"an & alone", "Q&A, a & b; &", "a&b=c&1;&;&#;"},
		{"references", "&amp; &lt; &gt; &quot; &apos; &#65; &#x41;", "&amp;&#65;"},
		{"escaped markup", "&lt;/Description&gt;&lt;!-- &lt;?x", "&lt;/Task&gt;"},
		{"bytes that are not UTF-8", "Zo\x89 \xef\xf0\xe8", "\xff"},
		{"a ComHandler with its Data", "x", "x</Arguments></Exec><ComHandler><ClassId>{0}</ClassId><Data>x</Data></ComHandler><Exec><Arguments>"},
	} {
		for _, on := range []bool{true, false} {
			want := State{Installed: true, Enabled: on}
			out := printed(on, r.description, r.arguments)
			if st, err := readTask([]byte(out)); err != nil || st != want {
				t.Errorf("%s: %+v, %v; want %+v", r.claim, st, err, want)
			}
			wide := []byte{0xFF, 0xFE}
			for _, u := range utf16.Encode([]rune(out)) {
				wide = append(wide, byte(u), byte(u>>8))
			}
			if st, err := readTask(wide); err != nil || st != want {
				t.Errorf("%s, in UTF-16: %+v, %v; want %+v", r.claim, st, err, want)
			}
		}
	}
}

// TestATaskWhoseAnswerIsRefusedIsStillRemoved: on Windows Remove of a task whose XML Query refuses
// deletes it, by the exit code of schtasks' /query alone, and succeeds.
//
// What it costs when this fails: a task Install registered, and then gave an error for, stays on the
// computer and starts its program at each login.
func TestATaskWhoseAnswerIsRefusedIsStillRemoved(t *testing.T) {
	t.Parallel()
	sys := &system{goos: "windows", held: true, task: []byte(printed(true, "a < b", ""))}
	p := Plan{Name: "app", Files: []File{{Body: printed(true, "x", ""), UTF16: true}}}
	if st, err := query(t.Context(), hostOf("windows"), p, sys.run); err == nil {
		t.Fatalf("the query reads %+v, want an error", st)
	}
	if err := remove(t.Context(), hostOf("windows"), p, sys.run); err != nil || sys.held {
		t.Errorf("remove: %v, and the task is held: %t", err, sys.held)
	}
	if !slices.ContainsFunc(sys.ran, func(argv []string) bool { return argv[1] == "/delete" }) {
		t.Errorf("remove ran %q, want a /delete", sys.ran)
	}
}
