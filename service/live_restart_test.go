//go:build live

package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// What Task Scheduler holds as a task's last run result before its first run, and after a start that
// found no program (HRESULT_FROM_WIN32 of ERROR_FILE_NOT_FOUND).
const (
	taskNotRunYet uint64 = 0x41303
	taskNoProgram uint64 = 0x80070002
)

// taskResult is the last run result Task Scheduler holds of the task name, as a number: what its
// program exited with, or the error of a start that failed.
func taskResult(t *testing.T, run Runner, name string) uint64 {
	t.Helper()
	out, code, err := run(t.Context(), []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "(Get-ScheduledTaskInfo -TaskName '" + name + "').LastTaskResult"})
	if err != nil || code != 0 {
		t.Fatalf("Get-ScheduledTaskInfo %s: exit %d, %v: %s", name, code, err, bytes.TrimSpace(out))
	}
	n, err := strconv.ParseUint(string(bytes.TrimSpace(out)), 10, 32)
	if err != nil {
		t.Fatalf("the last run result of %s is no number: %v", name, err)
	}
	return n
}

// restarted is d as a made-up task of the user's scope with RestartOnFailure, whose program adds a
// number to the file pids each time it runs. It is not installed yet, and what it runs is ended after
// the test.
func restarted(t *testing.T, pids string, d Description) loginUnit {
	t.Helper()
	p, run := runningPlan(t)
	d.Name, d.Restart = p.Name, RestartOnFailure
	p, err := d.Plan()
	if err != nil {
		t.Fatal(err)
	}
	u := loginUnit{p: p, run: run, pids: pids}
	t.Cleanup(func() { u.killLast(t) })
	return u
}

// inSeconds is p with a trigger that starts it once, 20 seconds from now, in place of its logon
// trigger. A start boundary with no zone is the computer's local time.
func inSeconds(t *testing.T, p Plan) Plan {
	t.Helper()
	f := p.Files[0]
	at := time.Now().Add(20 * time.Second).Format("2006-01-02T15:04:05")
	f.Body = strings.Replace(f.Body, "<LogonTrigger><Enabled>true</Enabled></LogonTrigger>", "<TimeTrigger><StartBoundary>"+at+"</StartBoundary><Enabled>true</Enabled></TimeTrigger>", 1)
	if f.Body == p.Files[0].Body {
		t.Fatal("the plan's XML has no logon trigger to replace")
	}
	p.Files = []File{f}
	return p
}

// failedStart is a task with RestartOnFailure whose one Start found no program, as its last run result
// says, and whose program was then put there: a copy of cmd.exe. It fails the test, and puts nothing
// there, when no failed start is seen in 30 seconds.
func failedStart(t *testing.T, system string) loginUnit {
	t.Helper()
	folder := t.TempDir()
	program := filepath.Join(folder, "app.exe")
	u := restarted(t, filepath.Join(folder, "pids"), Description{Argv: []string{program, "/c", "echo 0 >>pids"}, Dir: folder})
	installed(t, u.p, u.run)
	if got := taskResult(t, u.run, u.p.Name); got != taskNotRunYet {
		t.Errorf("before the first start the last run result is %#x, want %#x", got, taskNotRunYet)
	}
	if err := Start(t.Context(), u.p, u.run); err != nil {
		t.Errorf("Start of a task whose program is not there: %v", err)
	}
	var got uint64
	if !within(30*time.Second, func() bool { got = taskResult(t, u.run, u.p.Name); return got == taskNoProgram }) {
		t.Fatalf("30 seconds after Start the last run result is %#x, want %#x: no failed start was seen, so nothing can be shown of a second one", got, taskNoProgram)
	}
	if _, err := os.Stat(u.pids); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the program ran before it was there: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(system, "cmd.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program+".new", body, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(program+".new", program); err != nil { // whole, whenever it is tried again
		t.Fatal(err)
	}
	return u
}

// TestATaskIsHeldWithItsRestartCountOnWindows: built with -tags live, on Windows, a made-up task with
// RestartOnFailure, installed and never started, is held by the system with the count of 999 the plan
// wrote, and with its Title, with every kind of odd character, as the task's description exactly. On
// another system it checks nothing, since only Task Scheduler has the setting.
//
// What it costs when this fails: Task Scheduler takes the task and drops its setting, and a program that
// could not be started is not tried again; or it shows a person another text than the task's title.
func TestATaskIsHeldWithItsRestartCountOnWindows(t *testing.T) {
	t.Parallel()
	if here().goos != "windows" {
		return
	}
	u := restarted(t, filepath.Join(t.TempDir(), "pids"), Description{Title: oddTitle, Argv: []string{filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")}})
	installed(t, u.p, u.run)
	out, code, err := u.run(t.Context(), []string{"schtasks", "/query", "/tn", u.p.Name, "/xml"})
	if held := bytes.ReplaceAll(out, []byte{0}, nil); err != nil || code != 0 || !bytes.Contains(held, []byte("<Count>999</Count>")) {
		t.Errorf("the system holds the task as (exit %d, %v) %s\nwant the plan's count of 999", code, err, held)
	}
	// As base64 of its UTF-8, since PowerShell prints text in the console's code page, and with no
	// progress, which it prints to its stderr, that run gives back with the output.
	out, code, err = u.run(t.Context(), []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$ProgressPreference = 'SilentlyContinue'; [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes((Get-ScheduledTask -TaskName '" + u.p.Name + "').Description))"})
	title, derr := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(out)))
	if err != nil || code != 0 || derr != nil || string(title) != oddTitle {
		t.Errorf("the system shows the task as %q (exit %d, %v, %v) from %s\nwant the title %q", title, code, err, derr, out, oddTitle)
	}
}

// codePage is the console's active code page, the number chcp prints last.
func codePage(t *testing.T, run Runner) string {
	t.Helper()
	out, code, err := run(context.WithoutCancel(t.Context()), []string{"chcp.com"})
	words := bytes.Fields(out)
	if err != nil || code != 0 || len(words) == 0 {
		t.Fatalf("chcp (exit %d, %v): %s", code, err, out)
	}
	return string(bytes.Trim(words[len(words)-1], "."))
}

// under437 is run, but for schtasks' /query, which it runs with the console in code page 437, and
// what the last of them printed.
func under437(run Runner) (Runner, *[]byte) {
	var last []byte
	return func(ctx context.Context, argv []string) ([]byte, int, error) {
		if len(argv) < 2 || argv[1] != "/query" {
			return run(ctx, argv)
		}
		out, code, err := run(ctx, []string{"cmd", "/c", "chcp 437 >nul & " + strings.Join(argv, " ")})
		last = out
		return out, code, err
	}, &last
}

// TestATaskIsReadUnderAnotherCodePageOnWindows: built with -tags live, on Windows, Query with the
// console in code page 437, which has none of the full-width signs, reads a made-up task with a
// full-width ampersand in its Title enabled, and not enabled after Disable; and it does not read as
// enabled a disabled one whose Title has full-width angle brackets, which Remove still deletes. On
// another system it checks nothing, since only schtasks prints in the console's code page.
//
// What it costs when this fails: on a computer whose console is not in UTF-8, Query is an error for a
// task with an ordinary title, or says of a disabled task that it is enabled.
func TestATaskIsReadUnderAnotherCodePageOnWindows(t *testing.T) {
	t.Parallel()
	if here().goos != "windows" {
		return
	}
	made := func(title string) loginUnit {
		u := restarted(t, filepath.Join(t.TempDir(), "pids"), Description{Title: title, Argv: []string{filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")}})
		installed(t, u.p, u.run)
		return u
	}
	// The page schtasks is given stays the console's until the cleanup, so what is not to meet it is first.
	u := made("Questions ＆ answers")
	angled := made("x＜/Description＞＜/RegistrationInfo＞＜Triggers＞＜LogonTrigger/＞＜/Triggers＞＜/Task＞")
	if err := Disable(t.Context(), angled.p, angled.run); err != nil {
		t.Fatalf("Disable of %s: %v", angled.p.Name, err)
	}
	page := codePage(t, u.run)
	t.Cleanup(func() {
		if out, code, err := u.run(context.WithoutCancel(t.Context()), []string{"chcp.com", page}); err != nil || code != 0 {
			t.Errorf("the console's code page could not be set back to %s (exit %d, %v): %s", page, code, err, out)
		}
	})
	run, printed := under437(u.run)
	for _, on := range []bool{true, false} {
		if !on {
			if err := Disable(t.Context(), u.p, u.run); err != nil {
				t.Fatalf("Disable of %s: %v", u.p.Name, err)
			}
		}
		if st, err := Query(t.Context(), u.p, run); err != nil || st != (State{Installed: true, Enabled: on}) || !bytes.Contains(*printed, []byte("Questions & answers")) {
			t.Errorf("with the ampersand, enabled %t: %+v, %v, from\n%s", on, st, err, *printed)
		}
	}
	run, printed = under437(angled.run)
	if st, err := Query(t.Context(), angled.p, run); (err == nil && st.Enabled) || !bytes.Contains(*printed, []byte("<LogonTrigger/>")) {
		t.Errorf("with the angle brackets, disabled: %+v, %v, from\n%s", st, err, *printed)
	}
	if err := Remove(t.Context(), angled.p, run); err != nil {
		t.Errorf("with the angle brackets, Remove: %v", err)
	}
}

// TestATaskGivenADoctypeAndACommentIsPrintedWithNeitherOnWindows: built with -tags live, on Windows, a
// made-up task whose plan has a DOCTYPE with no internal subset and a comment is installed, and
// schtasks prints it with no <! in it. On another system it checks nothing, since only Task Scheduler
// keeps a task so.
//
// What it costs when this fails: Install of a plan written by hand with a comment in it is an error,
// after the task is registered.
func TestATaskGivenADoctypeAndACommentIsPrintedWithNeitherOnWindows(t *testing.T) {
	t.Parallel()
	if here().goos != "windows" {
		return
	}
	u := restarted(t, filepath.Join(t.TempDir(), "pids"), Description{Argv: []string{filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")}})
	body := &u.p.Files[0].Body
	given := strings.Replace(*body, "?>", "?><!DOCTYPE Task><!-- by hand -->", 1)
	if given == *body {
		t.Fatalf("the plan has no declaration:\n%s", given)
	}
	*body = given
	installed(t, u.p, u.run)
	out, code, err := u.run(t.Context(), []string{"schtasks", "/query", "/tn", u.p.Name, "/xml"})
	if err != nil || code != 0 || bytes.Contains(out, []byte("<!")) {
		t.Errorf("schtasks (exit %d, %v) prints\n%s", code, err, out)
	}
}

// TestATaskIsTriedAgainWhenItsProgramCouldNotStartAndNotWhenItEndedOnWindows: built with -tags live,
// on Windows, five made-up tasks with RestartOnFailure, side by side, and one wait of 150 seconds. The
// first is started once with no program there, and its last run result reads "file not found"; its
// program is then put there, and has run by the end of the wait with no second Start. The other four
// ran once and not again in the 150 seconds after they ended: a program that exits with 3, run by
// Start and by a trigger, one ended by taskkill /F, and one ended by Stop. On another system it checks
// nothing, since only Task Scheduler reads the setting so. It takes about six minutes, so on Windows
// CI's daily run is what runs it: the live job of a pull request and of main is -short and skips it.
//
// What it costs when this fails: the docs tell a person that a program that crashed on Windows stays
// down, or that one that could not start is tried again, and Windows does otherwise.
func TestATaskIsTriedAgainWhenItsProgramCouldNotStartAndNotWhenItEndedOnWindows(t *testing.T) {
	t.Parallel()
	if here().goos != "windows" {
		return
	}
	if testing.Short() {
		t.Skip("daily run: waits 150 s for a task to be tried again")
	}
	const most = 150 * time.Second // two of the task's intervals of a minute, and a margin
	system := filepath.Join(os.Getenv("SystemRoot"), "System32")
	missing := failedStart(t, system)

	ended := []struct {
		how, then string
		u         loginUnit
	}{
		{how: "exits with 3, run by Start", then: "exit 3"},
		{how: "exits with 3, run by a trigger", then: "exit 3"},
		{how: "is killed", then: "Start-Sleep -Seconds 600"},
		{how: "is ended by Stop", then: "Start-Sleep -Seconds 600"},
	}
	for i := range ended {
		e := &ended[i]
		pids := filepath.Join(t.TempDir(), "pids")
		e.u = restarted(t, pids, Description{Argv: []string{filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"),
			"-NoProfile", "-NonInteractive", "-Command", "Add-Content -LiteralPath '" + pids + "' -Value $PID; " + e.then}})
		if e.how == "exits with 3, run by a trigger" {
			e.u.p = inSeconds(t, e.u.p)
			installed(t, e.u.p, e.u.run)
			continue
		}
		installed(t, e.u.p, e.u.run)
		if err := Start(t.Context(), e.u.p, e.u.run); err != nil {
			t.Fatalf("Start of the task whose program %s: %v", e.how, err)
		}
	}
	for _, e := range ended {
		if !within(time.Minute, func() bool { return len(e.u.ran(t)) > 0 }) {
			t.Fatalf("the task whose program %s ran nothing in a minute; its last run result is %#x", e.how, taskResult(t, e.u.run, e.u.p.Name))
		}
		switch e.how {
		case "is killed":
			if out, code, err := e.u.run(t.Context(), []string{"taskkill.exe", "/F", "/PID", strconv.Itoa(e.u.ran(t)[0])}); code != 0 || err != nil {
				t.Fatalf("taskkill /F: exit %d, %v: %s", code, err, bytes.TrimSpace(out))
			}
		case "is ended by Stop":
			if err := Stop(t.Context(), e.u.p, e.u.run); err != nil {
				t.Fatalf("Stop: %v", err)
			}
		}
		taskWhen(t, e.u.run, e.u.p.Name, "the end of the program that "+e.how, false)
		if got := taskResult(t, e.u.run, e.u.p.Name); e.then == "exit 3" && got != 3 {
			t.Errorf("the last run result of the task whose program %s is %#x, want 3", e.how, got)
		}
	}

	time.Sleep(most)
	if len(missing.ran(t)) == 0 {
		t.Errorf("the program that was not there at the first start has not run in the %v since it was put there; its task's last run result is %#x", most, taskResult(t, missing.run, missing.p.Name))
	}
	for _, e := range ended {
		if n := len(e.u.ran(t)); n != 1 {
			t.Errorf("%v after its end, the task whose program %s has run %d times, want 1; its last run result is %#x", most, e.how, n, taskResult(t, e.u.run, e.u.p.Name))
		}
	}
}
