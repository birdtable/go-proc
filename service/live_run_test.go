//go:build live

package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// runningPlan is a plan for a made-up unit on this system whose program runs until it is ended,
// in one of the package's folders (on Windows with no path), and the runner for its tool. On Linux
// it is a service the install starts; on macOS a job with no RunAtLoad, which runs when it is
// started; on Windows a task with no trigger. It skips the test, with the reason, where the system
// has no login session for it: no user manager on Linux, no gui domain on macOS.
func runningPlan(t *testing.T) (Plan, Runner) {
	t.Helper()
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	id := hex.EncodeToString(b)
	folders, err := Folders()
	if err != nil {
		t.Fatalf("the package's folders: %v", err)
	}
	switch here().goos {
	case "linux":
		run := realTool("XDG_RUNTIME_DIR=/run/user/" + strconv.Itoa(os.Getuid()))
		if out, code, err := run(t.Context(), []string{"systemctl", "--user", "show-environment"}); code != 0 || err != nil {
			t.Skipf("this system has no user manager for systemctl --user to reach (exit %d, %v): %s", code, err, bytes.TrimSpace(out))
		}
		name := "app-" + id + ".service"
		return Plan{Name: name, Files: []File{{Path: filepath.Join(folders[1], name), Body: "[Service]\nExecStart=" + Quote("linux", "/bin/sleep") + " 600\n\n[Install]\nWantedBy=default.target\n"}}}, run
	case "darwin":
		run := realTool()
		session := "gui/" + strconv.Itoa(os.Getuid())
		if _, code, err := run(t.Context(), []string{"launchctl", "print", session}); code != 0 || err != nil {
			t.Skipf("this system has no login session %s for launchctl to bootstrap into (exit %d, %v)", session, code, err)
		}
		return launchdPlan("com.example.app."+id, folders[0], "/bin/sleep", "600", false), run
	default:
		return Plan{Name: "app-" + id, Files: []File{{UTF16: true, Body: `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
<Settings><Enabled>true</Enabled><ExecutionTimeLimit>PT15M</ExecutionTimeLimit></Settings>
<Actions><Exec><Command>ping.exe</Command><Arguments>-n 600 127.0.0.1</Arguments></Exec></Actions>
</Task>
`}}}, realTool()
	}
}

// launchdPlan is a plan for the job label in folder running program with arg; with again, launchd
// runs it at load and again after each exit.
func launchdPlan(label, folder, program, arg string, again bool) Plan {
	keep := ""
	if again {
		keep = "<key>RunAtLoad</key><true/>\n<key>KeepAlive</key><true/>\n"
	}
	return Plan{Name: label, Files: []File{{Path: filepath.Join(folder, label+".plist"), Body: `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>` + Quote("darwin", label) + `</string>
<key>ProgramArguments</key><array><string>` + Quote("darwin", program) + `</string><string>` + Quote("darwin", arg) + `</string></array>
` + keep + `</dict></plist>
`}}}
}

// installed installs p and removes it after the test, whatever the test found.
func installed(t *testing.T, p Plan, run Runner) {
	t.Helper()
	t.Cleanup(func() {
		if err := Remove(context.WithoutCancel(t.Context()), p, run); err != nil {
			t.Errorf("the made-up unit %s could not be removed after the test: %v", p.Name, err)
		}
	})
	if err := Install(t.Context(), p, run); err != nil {
		t.Fatalf("the install of %s: %v", p.Name, err)
	}
}

// running is whether the system lists pid as a process, as ps -p answers.
func running(t *testing.T, run Runner, pid int) bool {
	t.Helper()
	_, code, err := run(context.WithoutCancel(t.Context()), []string{"ps", "-p", strconv.Itoa(pid)})
	if err != nil {
		t.Fatalf("ps -p %d: %v", pid, err)
	}
	return code == 0
}

// TestAMadeUpUnitIsStartedDetailedAndRestartedByTheSystemsOwnTool: built with -tags live, on this
// system's own tool in the user's scope, a made-up unit the system does not hold reads State{},
// PhaseUnknown and no error, and Start and Restart of it fail. Installed, then started, it reads
// installed, enabled and PhaseRunning with a pid on Linux and macOS, with Printed on macOS alone and
// the Path the plan wrote, as written or as its links resolve; a second Start leaves that pid running, which on macOS is the plain
// kickstart on a running job; Restart gives a different pid, the first one ended; and Remove leaves
// no unit and no program. On Windows, schtasks /end on a task that never ran, on one Start ran, and
// on one it then ended each exits 0 or endNotRunning, each code logged, and Start and two Restarts
// succeed with Detail reading Query's State and PhaseUnknown. On a system with no tool every call is ErrAbsent.
//
// What it costs when this fails: a start on macOS ends the job that runs, a restart leaves the old
// program running beside the new one or fails where nothing ran, or Detail reports a unit running
// that the system does not, which a program then shows a person or acts on.
func TestAMadeUpUnitIsStartedDetailedAndRestartedByTheSystemsOwnTool(t *testing.T) {
	t.Parallel()
	if !hasTool(here().goos) {
		p, run := livePlan(t)
		_, derr := Detail(t.Context(), p, run)
		for i, err := range []error{Start(t.Context(), p, run), Restart(t.Context(), p, run), derr} {
			if !errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("call %d on %s gave %v, want ErrAbsent", i, here().goos, err)
			}
		}
		return
	}
	p, run := runningPlan(t)
	if d, err := Detail(t.Context(), p, run); err != nil || d.Installed || d.Phase != PhaseUnknown || d.PID != 0 {
		t.Fatalf("before the install Detail reads %+v, %v; want nothing installed, PhaseUnknown and no error", d, err)
	}
	if err := Start(t.Context(), p, run); err == nil {
		t.Error("Start of a unit the system does not hold succeeded")
	}
	if err := Restart(t.Context(), p, run); err == nil {
		t.Error("Restart of a unit the system does not hold succeeded")
	}
	installed(t, p, run)
	if here().goos == "windows" {
		end := func(when string) {
			t.Helper()
			out, code, err := run(t.Context(), []string{"schtasks", "/end", "/tn", p.Name})
			t.Logf("schtasks /end on a task that %s: exit %d, %v: %s", when, code, err, bytes.TrimSpace(out))
			if err != nil || code != 0 && code != endNotRunning {
				t.Errorf("schtasks /end on a task that %s exits %d, %v; want 0 or endNotRunning, %d", when, code, err, endNotRunning)
			}
		}
		end("never ran")
		if err := Start(t.Context(), p, run); err != nil {
			t.Fatalf("Start: %v", err)
		}
		end("runs")
		end("ran and was ended")
		for _, name := range []string{"Restart", "Restart again"} {
			if err := Restart(t.Context(), p, run); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		if d, err := Detail(t.Context(), p, run); err != nil || !d.Installed || !d.Enabled || d.Phase != PhaseUnknown || d.Printed {
			t.Errorf("Detail of the task reads %+v, %v; want installed, enabled, PhaseUnknown and not Printed", d, err)
		}
		return
	}
	read := func(step string) Details {
		t.Helper()
		if here().goos == "darwin" { // past xpcproxy, so a kickstart meets a job that runs
			printWhen(t, run, p.Name, func(k map[string]string) bool { return k["state"] == "running" && k["pid"] != "" })
		}
		d, err := Detail(t.Context(), p, run)
		if err != nil || !d.Installed || !d.Enabled || d.Phase != PhaseRunning || d.PID <= 0 || !samePath(t, d.Path, p.Files[0].Path) || d.Printed != (here().goos == "darwin") {
			t.Fatalf("%s Detail reads %+v, %v; want installed, enabled, PhaseRunning with a pid, the Path %s, and Printed on macOS alone", step, d, err, p.Files[0].Path)
		}
		return d
	}
	if err := Start(t.Context(), p, run); err != nil {
		t.Fatalf("Start: %v", err)
	}
	first := read("after Start")
	if err := Start(t.Context(), p, run); err != nil {
		t.Fatalf("a second Start: %v", err)
	}
	if again := read("after a second Start"); again.PID != first.PID || !running(t, run, first.PID) {
		t.Fatalf("a second Start on a unit that runs as %d left %d running, and %d is listed: %t; want the first run left as it was", first.PID, again.PID, first.PID, running(t, run, first.PID))
	}
	if err := Restart(t.Context(), p, run); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if after := read("after Restart"); after.PID == first.PID || running(t, run, first.PID) {
		t.Fatalf("Restart of a unit that ran as %d gives %d, and %d is listed: %t; want another pid, the first ended", first.PID, after.PID, first.PID, running(t, run, first.PID))
	}
	last := read("before the removal")
	if err := Remove(t.Context(), p, run); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if d, err := Detail(t.Context(), p, run); err != nil || d.Installed || d.Phase != PhaseUnknown {
		t.Errorf("after Remove Detail reads %+v, %v; want nothing installed and PhaseUnknown", d, err)
	}
	if running(t, run, last.PID) {
		t.Errorf("after Remove the unit's program %d is still listed", last.PID)
	}
	if _, err := os.Stat(p.Files[0].Path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the unit's file is there after Remove: %v", err)
	}
}

// TestLaunchctlPrintsOfEachCaseAreReadAndRecordedOnMacOS: built with -tags live, on macOS, a job
// running /bin/sleep after Start, a KeepAlive job whose /usr/bin/false launchd has scheduled to
// spawn again, and a job whose copy of /bin/sleep outside /bin code signing refused each read as
// launchctl prints them: PhaseRunning with a pid, PhaseFailed with none, and PhaseFailed with none
// and the reason as printed. Each print is logged as a line "record <case> <macOS version>
// <base64>", its environment blocks emptied and the home folder, user name and host name written as
// /Users/someone, someone and host, for service/testdata. The code signing case skips, with the reason,
// where that macOS runs the copy. On another system it checks nothing.
//
// What it costs when this fails: Detail's reading of launchd's keys, which name a print for a
// person, is not what this macOS prints, so a job that runs reads stopped or one refused reads
// running.
func TestLaunchctlPrintsOfEachCaseAreReadAndRecordedOnMacOS(t *testing.T) {
	t.Parallel()
	if here().goos != "darwin" {
		return
	}
	probe, run := runningPlan(t)
	version, code, err := run(t.Context(), []string{"sw_vers", "-productVersion"})
	if err != nil || code != 0 {
		t.Fatalf("sw_vers -productVersion: exit %d, %v", code, err)
	}
	folder := filepath.Dir(probe.Files[0].Path)
	cases := []struct {
		name    string
		plan    func(t *testing.T) Plan
		start   bool
		settled func(keys map[string]string) bool
		phase   Phase
	}{
		{"running", func(*testing.T) Plan { return probe }, true, func(k map[string]string) bool { return k["state"] == "running" && k["pid"] != "" }, PhaseRunning},
		{"spawn-scheduled", func(*testing.T) Plan {
			return launchdPlan(probe.Name+".again", folder, "/usr/bin/false", "x", true)
		}, false, func(k map[string]string) bool { return k["state"] == "spawn scheduled" }, PhaseFailed},
		{"codesigning", func(t *testing.T) Plan {
			body, err := os.ReadFile("/bin/sleep")
			if err != nil {
				t.Fatal(err)
			}
			copied := filepath.Join(t.TempDir(), "sleep")
			if err := os.WriteFile(copied, body, 0o700); err != nil {
				t.Fatal(err)
			}
			return launchdPlan(probe.Name+".copy", folder, copied, "600", false)
		}, true, func(k map[string]string) bool { return k["state"] == "running" || k["state"] == "not running" }, PhaseFailed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := c.plan(t)
			installed(t, p, run)
			if c.start {
				if err := Start(t.Context(), p, run); err != nil {
					t.Fatalf("Start: %v", err)
				}
			}
			out := printWhen(t, run, p.Name, c.settled)
			d, err := readLaunchd(out)
			if c.name == "codesigning" && !strings.Contains(d.Reason, "CODESIGNING") {
				t.Skipf("macOS %s ran the copy of /bin/sleep outside /bin with no code signing refusal: Detail reads %+v, %v", bytes.TrimSpace(version), d, err)
			}
			if err != nil || d.Phase != c.phase || (d.PID > 0) != (c.phase == PhaseRunning) || !samePath(t, d.Path, p.Files[0].Path) || !d.Printed {
				t.Errorf("the print reads %+v, %v; want %d, a pid only when running, the Path %s, and Printed", d, err, c.phase, p.Files[0].Path)
			}
			t.Logf("record %s %s %s", c.name, bytes.TrimSpace(version), base64.StdEncoding.EncodeToString(scrubbed(t, out, filepath.Dir(p.Files[0].Path))))
		})
	}
}

// printWhen is launchctl print of label once settled holds of its keys, read every 100ms for up to
// 20 seconds: launchd answers kickstart and bootstrap before the job's spawn has settled, and
// schedules a KeepAlive job's next spawn up to 10 seconds after its exit.
func printWhen(t *testing.T, run Runner, label string, settled func(map[string]string) bool) []byte {
	t.Helper()
	target := "gui/" + strconv.Itoa(os.Getuid()) + "/" + label
	deadline := time.Now().Add(20 * time.Second)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		out, code, err := run(t.Context(), []string{"launchctl", "print", target})
		if err != nil || code != 0 {
			t.Fatalf("launchctl print %s: exit %d, %v", label, code, err)
		}
		keys := launchdKeys(out)
		if settled(keys) {
			return out
		}
		if time.Now().After(deadline) {
			t.Fatalf("launchctl print %s did not settle in 20 seconds: state %q, pid %q", label, keys["state"], keys["pid"])
		}
		<-tick.C
	}
}

// scrubbed is a print with every environment block's lines left out, and the plan's folder, the
// home folder, the user name and the host name written as /Users/someone/Library/LaunchAgents,
// /Users/someone, someone and host, and the temp folder as /tmp, so the file holds nothing of the
// machine or person that recorded it. Each folder is replaced as its links resolve, and then as
// written: on a runner whose home is below TMPDIR, launchd prints /private/var for /var. It fails
// the test, naming no value, where one of them remains.
func scrubbed(t *testing.T, out []byte, folder string) []byte {
	t.Helper()
	var b strings.Builder
	skip := ""
	for line := range strings.Lines(string(out)) {
		trimmed := strings.TrimSpace(line)
		switch {
		case skip != "":
			if strings.TrimRight(line, "\n") == skip {
				b.WriteString(line)
				skip = ""
			}
			continue
		case strings.HasSuffix(trimmed, "environment = {"):
			skip = line[:len(line)-len(strings.TrimLeft(line, "\t"))] + "}"
		}
		b.WriteString(line)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	short, _, _ := strings.Cut(host, ".")
	var pairs []string
	for _, f := range [][2]string{{folder, "/Users/someone/Library/LaunchAgents"}, {home, "/Users/someone"}, {strings.TrimSuffix(os.TempDir(), "/"), "/tmp"}} {
		if resolved, err := filepath.EvalSymlinks(f[0]); err == nil && resolved != f[0] {
			pairs = append(pairs, resolved, f[1]) // first: launchd prints /private/var where the folder is /var
		}
		pairs = append(pairs, f[0], f[1])
	}
	pairs = append(pairs, host, "host", short, "host", me.Username, "someone")
	text := strings.NewReplacer(pairs...).Replace(b.String())
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i] != "" && strings.Contains(text, pairs[i]) {
			t.Fatalf("the scrubbed print still holds value %d of the machine or person that recorded it", i/2)
		}
	}
	return []byte(text)
}

// samePath says whether got, a Path Detail read, is the file at want, as written or as its links
// resolve: launchd prints the path it resolved, /private/var for a plan's /var.
func samePath(t *testing.T, got, want string) bool {
	t.Helper()
	if got == want {
		return true
	}
	resolved, err := filepath.EvalSymlinks(want)
	return err == nil && got == resolved
}
