//go:build live

package service

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// loginUnit is a made-up unit with something to start it at login, whose program runs until it is
// ended, and what tells whether it runs.
type loginUnit struct {
	p    Plan
	run  Runner
	pids string // on Windows, the file each run of the program adds its pid to
}

// newLoginUnit is a loginUnit of the user's scope, not installed yet and removed after the test: on
// Linux and macOS runningPlan's, on macOS with RunAtLoad and KeepAlive, so that launchd runs it as
// soon as it is bootstrapped; on Windows a Description's own task.
func newLoginUnit(t *testing.T) loginUnit {
	t.Helper()
	p, run := runningPlan(t)
	u := loginUnit{p: p, run: run}
	switch here().goos {
	case "darwin":
		u.p = launchdPlan(p.Name, filepath.Dir(p.Files[0].Path), "/bin/sleep", "600", true)
	case "windows":
		shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		u.pids = filepath.Join(t.TempDir(), "pids")
		var err error
		u.p, err = Description{Name: p.Name, Argv: []string{shell, "-NoProfile", "-NonInteractive", "-Command",
			"Add-Content -LiteralPath '" + u.pids + "' -Value $PID; Start-Sleep -Seconds 600"}}.Plan()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if err := Remove(context.WithoutCancel(t.Context()), u.p, u.run); err != nil {
			t.Errorf("the made-up unit %s could not be removed after the test: %v", u.p.Name, err)
		}
		u.killLast(t)
	})
	return u
}

// killLast ends the last run of the task's program after the test. Only that one can be running still,
// and only while its pid is a PowerShell's: Windows gives the pid of a program that ended to another.
func (u loginUnit) killLast(t *testing.T) {
	t.Helper()
	if pids := u.ran(t); len(pids) > 0 {
		_, _, _ = u.run(context.WithoutCancel(t.Context()), []string{"taskkill.exe", "/F", "/PID", strconv.Itoa(pids[len(pids)-1]), "/FI", "IMAGENAME eq powershell.exe"})
	}
}

// ran is the pid of each run of the task so far, the first one first; none on another system.
func (u loginUnit) ran(t *testing.T) []int {
	t.Helper()
	b, err := os.ReadFile(u.pids)
	if err != nil {
		return nil // no run yet, or the program is writing it
	}
	var pids []int
	for f := range strings.FieldsSeq(string(b)) {
		pid, err := strconv.Atoi(f)
		if err != nil {
			t.Fatalf("the pids file holds %q", b)
		}
		pids = append(pids, pid)
	}
	return pids
}

// now is the pid of the unit's program, 0 when none runs.
func (u loginUnit) now(t *testing.T) int {
	t.Helper()
	if here().goos != "windows" {
		d, err := Detail(t.Context(), u.p, u.run)
		if err != nil {
			t.Fatalf("Detail: %v", err)
		}
		return d.PID
	}
	pids := u.ran(t)
	if len(pids) == 0 {
		return 0
	}
	last := pids[len(pids)-1]
	out, _, err := u.run(t.Context(), []string{"tasklist.exe", "/NH", "/FO", "CSV", "/FI", "PID eq " + strconv.Itoa(last)})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte(`"`+strconv.Itoa(last)+`"`)) {
		return 0
	}
	return last
}

// runs waits up to 40 seconds, every 100ms, for the unit to run a program that is not the pid not,
// and gives its pid.
func (u loginUnit) runs(t *testing.T, step string, not int) int {
	t.Helper()
	pid := 0
	if !within(40*time.Second, func() bool { pid = u.now(t); return pid != 0 && pid != not }) {
		t.Fatalf("after %s the unit ran no program other than %d in 40 seconds", step, not)
	}
	return pid
}

// within asks held every 100ms, for at most limit, and says whether it came to be true.
func within(limit time.Duration, held func() bool) bool {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for end := time.Now().Add(limit); time.Now().Before(end); <-tick.C {
		if held() {
			return true
		}
	}
	return false
}

// stays reads for 3 seconds, every 100ms, that the unit's program is pid, 0 for none: an end or a
// start the tool was told of can come after it answered.
func (u loginUnit) stays(t *testing.T, step string, pid int) {
	t.Helper()
	got := pid
	if within(3*time.Second, func() bool { got = u.now(t); return got != pid }) {
		t.Fatalf("after %s the unit's program is %d, want %d as before it", step, got, pid)
	}
}

// reads fails the test unless Query and Detail read the unit as installed and enabled as told.
func (u loginUnit) reads(t *testing.T, step string, installed, enabled bool) {
	t.Helper()
	st, qerr := Query(t.Context(), u.p, u.run)
	d, derr := Detail(t.Context(), u.p, u.run)
	if qerr != nil || derr != nil || st.Installed != installed || st.Enabled != enabled || d.Installed != installed || d.Enabled != enabled {
		t.Fatalf("after %s Query reads %+v (%v) and Detail %+v (%v); want installed %t and enabled %t", step, st, qerr, d, derr, installed, enabled)
	}
}

// TestAMadeUpUnitIsSetToStartAtLoginAndNotWithNothingStartedOrStopped: built with -tags live, on this
// system's own tool in the user's scope, Disable of a made-up unit the system does not hold is no
// error and installs nothing. Enable of it reads installed and enabled, and for 3 seconds nothing
// runs; Stop of it is then no error, and Start runs it. Disable while it runs, twice, reads installed
// and not enabled, and Enable again enabled, its program the same pid for 3 seconds after each. After
// a Disable while it runs, Install reads enabled, with the same pid on Linux and Windows and another
// on macOS, which it restarts; Stop ends the program, and leaves the unit installed on Linux and
// Windows and nothing on macOS, where Start is then an error; Enable and Start run it again; and Remove
// leaves no unit, and on Linux and macOS no program. It is removed after the test whatever the test
// found. On a system with no tool both calls are ErrAbsent.
//
// What it costs when this fails: a person who turns "start at login" off loses the program they use,
// one who turns it on has a second one started, or the program is there at the next login, or is not,
// against what they set.
func TestAMadeUpUnitIsSetToStartAtLoginAndNotWithNothingStartedOrStopped(t *testing.T) {
	t.Parallel()
	if !hasTool(here().goos) {
		p, run := livePlan(t)
		for i, err := range []error{Enable(t.Context(), p, run), Disable(t.Context(), p, run)} {
			if !errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("call %d on %s gave %v, want ErrAbsent", i, here().goos, err)
			}
		}
		return
	}
	u := newLoginUnit(t)
	mac := here().goos == "darwin"
	do := func(step string, call func(context.Context, Plan, Runner) error) {
		t.Helper()
		if err := call(t.Context(), u.p, u.run); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
	}

	do("Disable of a unit not installed", Disable)
	u.reads(t, "Disable of a unit not installed", false, false)
	do("Enable", Enable)
	u.reads(t, "Enable", true, true)
	u.stays(t, "Enable", 0)
	do("Stop of a unit enabled and never run", Stop)
	u.reads(t, "Stop of a unit enabled and never run", true, true)
	do("Start after Enable", Start)
	pid := u.runs(t, "Start after Enable", 0)

	for _, step := range []string{"Disable while it runs", "Disable again"} {
		do(step, Disable)
		u.reads(t, step, true, false)
		u.stays(t, step, pid)
	}
	do("Enable while it runs", Enable)
	u.reads(t, "Enable while it runs", true, true)
	u.stays(t, "Enable while it runs", pid)

	do("Disable before an Install", Disable)
	do("Install after Disable", Install)
	u.reads(t, "Install after Disable", true, true)
	if mac {
		pid = u.runs(t, "Install after Disable", pid)
	} else {
		u.stays(t, "Install after Disable", pid)
	}

	do("Disable before a Stop", Disable)
	do("Stop after Disable", Stop)
	if !within(20*time.Second, func() bool { return u.now(t) == 0 }) {
		t.Fatalf("after Disable and Stop the unit's program %d is still there after 20 seconds", pid)
	}
	u.reads(t, "Stop after Disable", !mac, false)
	if mac {
		if err := Start(t.Context(), u.p, u.run); err == nil || !strings.Contains(err.Error(), "Install the plan") {
			t.Errorf("Start after Disable and Stop: %v, want an error that names Install", err)
		}
	}
	do("Enable after Stop", Enable)
	do("Start after Enable and Stop", Start)
	pid = u.runs(t, "Start after Enable and Stop", pid)

	do("Disable before a Remove", Disable)
	do("Remove after Disable", Remove)
	u.reads(t, "Remove after Disable", false, false)
	if here().goos != "windows" {
		goneWhen(t, u.run, pid, "Remove after Disable")
	}
}

// hostedOnly skips the test anywhere but on a runner GitHub hosts, by its RUNNER_ENVIRONMENT, which
// TestMain keeps: what the test leaves behind no command removes, and a self-hosted runner, which sets
// GITHUB_ACTIONS too, can be a person's own computer.
func hostedOnly(t *testing.T) {
	t.Helper()
	if got := os.Getenv("RUNNER_ENVIRONMENT"); got != "github-hosted" {
		t.Skipf("%s leaves a line on launchd's disabled list for good, so it runs only on a runner GitHub hosts, and RUNNER_ENVIRONMENT is %q", t.Name(), got)
	}
}

// disabledEntry is the word launchctl print-disabled gives label in the login session's domain,
// disabled or enabled, and "" when the list has no line for it. A word that is neither fails the test,
// since the list is text for a person and may be written otherwise on another macOS.
func disabledEntry(t *testing.T, run Runner, session, label string) string {
	t.Helper()
	out, code, err := run(context.WithoutCancel(t.Context()), []string{"launchctl", "print-disabled", session})
	if err != nil || code != 0 {
		t.Fatalf("launchctl print-disabled %s: exit %d, %v: %s", session, code, err, out)
	}
	for line := range strings.Lines(string(out)) {
		word, ok := strings.CutPrefix(strings.TrimSpace(line), strconv.Quote(label)+" => ")
		if !ok {
			continue
		}
		if word != "disabled" && word != "enabled" {
			t.Fatalf("launchctl print-disabled %s gives %s the word %q, want disabled or enabled", session, label, word)
		}
		return word
	}
	return ""
}

// TestALabelOnLaunchdsDisabledListIsNotReadAsEnabled: built with -tags live, on macOS, in the login
// session, a made-up label that launchctl disable put on launchd's list of disabled labels, with its
// plist on disk, is refused by Enable as ErrOnDisabledList and read by Query and Detail as installed
// and not enabled, and Start of it is an error, as launchd does not load it. The control is the same
// label after launchctl enable: Enable is no error, Query and Detail read it enabled, and Start runs
// it, so the list alone made the difference. Disabled again while it runs, it is refused by Install
// too, with its plist unchanged and with a changed one, and runs on with the same pid by the plist it
// had. On another system it checks nothing, since only launchd keeps such a list.
//
// The label is off the list again after the test, whatever the test found. launchctl has no command
// that drops a line, so a label that had none keeps one that says enabled, and the test runs only on a
// runner GitHub hosts, which is thrown away after the job.
//
// What it costs when this fails: a person who once disabled the label by hand is told that the
// program starts at login, and at the next login nothing starts.
func TestALabelOnLaunchdsDisabledListIsNotReadAsEnabled(t *testing.T) {
	t.Parallel()
	if here().goos != "darwin" {
		return
	}
	hostedOnly(t)
	u := newLoginUnit(t)
	session := "gui/" + strconv.Itoa(os.Getuid())
	set := func(verb, want string) {
		t.Helper()
		out, code, err := u.run(context.WithoutCancel(t.Context()), []string{"launchctl", verb, session + "/" + u.p.Name})
		if err != nil || code != 0 {
			t.Fatalf("launchctl %s of %s: exit %d, %v: %s", verb, u.p.Name, code, err, out)
		}
		if got := disabledEntry(t, u.run, session, u.p.Name); got != want {
			t.Fatalf("after launchctl %s the list's word for %s is %q, want %q", verb, u.p.Name, got, want)
		}
	}
	if got := disabledEntry(t, u.run, session, u.p.Name); got != "" {
		t.Fatalf("before the test the list has %q for the made-up label %s, want no line", got, u.p.Name)
	}
	if err := Enable(t.Context(), u.p, u.run); err != nil {
		t.Fatalf("Enable of a label the list has no line for: %v", err)
	}
	u.reads(t, "Enable of a label the list has no line for", true, true)
	t.Cleanup(func() { set("enable", "enabled") })

	set("disable", "disabled")
	if err := Enable(t.Context(), u.p, u.run); !errors.Is(err, ErrOnDisabledList) {
		t.Errorf("Enable of a label on launchd's disabled list gives %v, want ErrOnDisabledList", err)
	}
	st, qerr := Query(t.Context(), u.p, u.run)
	d, derr := Detail(t.Context(), u.p, u.run)
	t.Logf("on the list, Query reads %+v (%v) and Detail %+v (%v)", st, qerr, d, derr)
	if want := (State{Installed: true}); qerr != nil || derr != nil || st != want || d.State != want {
		t.Errorf("Query reads %+v (%v) and Detail %+v (%v) for a label on launchd's disabled list, want %+v of both and no error", st, qerr, d.State, derr, want)
	}
	err := Start(t.Context(), u.p, u.run)
	t.Logf("on the list, Start gives: %v", err)
	if err == nil {
		t.Errorf("Start of a label on launchd's disabled list is no error, so launchd loads it all the same")
	}
	if got := disabledEntry(t, u.run, session, u.p.Name); got != "disabled" {
		t.Errorf("after Enable and Start the list's word for %s is %q, want disabled: neither is to take it off", u.p.Name, got)
	}

	set("enable", "enabled")
	if err := Enable(t.Context(), u.p, u.run); err != nil {
		t.Fatalf("Enable of a label off the list: %v", err)
	}
	u.reads(t, "Enable of a label off the list", true, true)
	if err := Start(t.Context(), u.p, u.run); err != nil {
		t.Fatalf("Start of a label off the list: %v", err)
	}
	pid := u.runs(t, "Start of a label off the list", 0)

	set("disable", "disabled")
	changed := launchdPlan(u.p.Name, filepath.Dir(u.p.Files[0].Path), "/bin/sleep", "601", true)
	for what, p := range map[string]Plan{"its own plist": u.p, "a changed plist": changed} {
		if err := Install(t.Context(), p, u.run); !errors.Is(err, ErrOnDisabledList) {
			t.Errorf("Install of %s, of a label on the list that runs, gives %v, want ErrOnDisabledList", what, err)
		}
		if got := u.now(t); got != pid {
			t.Errorf("after the refused Install of %s the label runs pid %d, want %d still", what, got, pid)
		}
		if b, err := os.ReadFile(u.p.Files[0].Path); err != nil || !bytes.Equal(b, u.p.Files[0].Bytes()) {
			t.Errorf("after the refused Install of %s the plist on disk holds %q (%v), want the one that runs", what, b, err)
		}
	}
}
