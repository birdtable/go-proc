package service

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestARestartOnMacOSKickstartsAgainOnlyWhereThePrintShowsNoRunningPid: on macOS, Restart runs
// kickstart -k and then print; where the print shows no pid line, or a pid in a state other than
// running (xpcproxy, as launchd prints a spawn code signing has yet to refuse), one plain kickstart
// follows and nothing more; with pid = 42 in state running it runs nothing after the print. A
// kickstart -k that fails runs nothing after it.
//
// What it costs when this fails: a job whose first spawn after -k was refused stays down after a
// Restart that reported success, or a job that runs is kickstarted a second time for nothing.
func TestARestartOnMacOSKickstartsAgainOnlyWhereThePrintShowsNoRunningPid(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := plans(dir)["darwin"]
	hard := []string{"launchctl", "kickstart", "-k", "gui/501/com.example.app"}
	lprint := []string{"launchctl", "print", "gui/501/com.example.app"}
	plain := []string{"launchctl", "kickstart", "gui/501/com.example.app"}
	rows := []struct {
		claim, print string
		hardCode     int
		want         [][]string
		fails        bool
	}{
		{"no pid line", "gui/501/com.example.app = {\n\tstate = not running\n\truns = 2\n}\n", 0, [][]string{hard, lprint, plain}, false},
		{"pid 42, running", "gui/501/com.example.app = {\n\tstate = running\n\tpid = 42\n}\n", 0, [][]string{hard, lprint}, false},
		{"pid 42 in xpcproxy", "gui/501/com.example.app = {\n\tstate = xpcproxy\n\tpid = 42\n}\n", 0, [][]string{hard, lprint, plain}, false},
		{"a nested pid alone", "gui/501/com.example.app = {\n\tstate = not running\n\tendpoints = {\n\t\tpid = 42\n\t}\n}\n", 0, [][]string{hard, lprint, plain}, false},
		{"kickstart -k fails", "", 113, [][]string{hard}, true},
	}
	for _, r := range rows {
		var ran [][]string
		run := func(_ context.Context, argv []string) ([]byte, int, error) {
			ran = append(ran, argv)
			switch {
			case slices.Equal(argv, hard):
				return nil, r.hardCode, nil
			case slices.Equal(argv, lprint):
				return []byte(r.print), 0, nil
			}
			return nil, 0, nil
		}
		err := restart(t.Context(), hostOf("darwin", dir), p, run)
		if (err != nil) != r.fails || !slices.EqualFunc(ran, r.want, slices.Equal) {
			t.Errorf("%s: ran %q, %v; want %q and an error: %t", r.claim, ran, err, r.want, r.fails)
		}
	}
}

// TestDetailReadsEachSystemsAnswer: Detail reads systemd's properties with Printed false, ActiveState
// failed with Result exit-code as PhaseFailed and the Result as the Reason; launchd's one-tab keys
// with Printed true, a print with no pid line as PID 0, a label not held (exit 113) as Details{} with
// no error; and on Windows Query's State and PhaseUnknown. A pid that is no process id is an error.
//
// What it costs when this fails: a program shows a failed unit as stopped, takes a nested key's pid
// for the job's, or acts on a pid the tool never gave.
func TestDetailReadsEachSystemsAnswer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := plans(dir)
	on, held := State{Installed: true, Enabled: true}, State{Installed: true} // held by launchd, with no plist on disk
	rows := []struct {
		claim, goos, out string
		code             int
		want             Details
		fails            bool
	}{
		{"systemd: failed by its exit code", "linux", "LoadState=loaded\nUnitFileState=enabled\nActiveState=failed\nSubState=failed\nResult=exit-code\nMainPID=0\nFragmentPath=/u/app.service\n", 0,
			Details{Installed: true, Enabled: true, ActiveKnown: true, Phase: PhaseFailed, Path: "/u/app.service", Reason: "exit-code"}, false},
		{"systemd: running", "linux", "LoadState=loaded\nUnitFileState=enabled\nActiveState=active\nSubState=running\nResult=success\nMainPID=4242\nFragmentPath=/u/app.service\n", 0,
			Details{Installed: true, Enabled: true, Active: true, ActiveKnown: true, Phase: PhaseRunning, PID: 4242, Path: "/u/app.service"}, false},
		{"systemd: stopped", "linux", "LoadState=loaded\nUnitFileState=disabled\nActiveState=inactive\nSubState=dead\nResult=success\nMainPID=0\nFragmentPath=/u/app.service\n", 0,
			Details{Installed: true, ActiveKnown: true, Phase: PhaseStopped, Path: "/u/app.service"}, false},
		{"systemd: between two states", "linux", "LoadState=loaded\nUnitFileState=enabled\nActiveState=deactivating\nSubState=stop-sigterm\nResult=success\nMainPID=7\nFragmentPath=/u/app.service\n", 0,
			Details{Installed: true, Enabled: true, ActiveKnown: true, PID: 7, Path: "/u/app.service"}, false},
		{"systemd: not held", "linux", "LoadState=not-found\nUnitFileState=\nActiveState=inactive\nSubState=dead\nResult=success\nMainPID=0\nFragmentPath=\n", 0,
			Details{ActiveKnown: true}, false},
		{"systemd: a MainPID that is no pid", "linux", "LoadState=loaded\nUnitFileState=enabled\nActiveState=active\nSubState=running\nResult=success\nMainPID=x\nFragmentPath=/u/app.service\n", 0, Details{}, true},
		{"launchd: running", "darwin", "gui/501/com.example.app = {\n\tpath = /p.plist\n\tstate = running\n\tjob state = running\n\tpid = 42\n\tlast exit code = (never exited)\n}\n", 0,
			Details{State: held, Phase: PhaseRunning, PID: 42, Path: "/p.plist", Printed: true}, false},
		{"launchd: no pid line, exited 0", "darwin", "gui/501/com.example.app = {\n\tpath = /p.plist\n\tstate = not running\n\tlast exit code = 0\n}\n", 0,
			Details{State: held, Phase: PhaseStopped, Path: "/p.plist", Printed: true}, false},
		{"launchd: exited 1, spawn scheduled", "darwin", "gui/501/com.example.app = {\n\tstate = spawn scheduled\n\tlast exit code = 1\n}\n", 0,
			Details{State: held, Phase: PhaseFailed, Printed: true}, false},
		{"launchd: ended by a signal", "darwin", "gui/501/com.example.app = {\n\tstate = not running\n\tlast terminating signal = Killed: 9\n}\n", 0,
			Details{State: held, Phase: PhaseFailed, Printed: true}, false},
		{"launchd: refused by code signing", "darwin", "gui/501/com.example.app = {\n\tstate = not running\n\tlast exit reason = OS_REASON_CODESIGNING | Launch Constraint Violation\n}\n", 0,
			Details{State: held, Phase: PhaseFailed, Reason: "OS_REASON_CODESIGNING | Launch Constraint Violation", Printed: true}, false},
		{"launchd: a nested pid is not the job's", "darwin", "gui/501/com.example.app = {\n\tstate = not running\n\tendpoints = {\n\t\tpid = 9\n\t}\n}\n", 0,
			Details{State: held, Phase: PhaseStopped, Printed: true}, false},
		{"launchd: no state key", "darwin", "gui/501/com.example.app = {\n}\n", 0, Details{State: held, Printed: true}, false},
		{"launchd: not held", "darwin", "Could not find service", 113, Details{}, false},
		{"launchd: no such domain", "darwin", "", 112, Details{}, true},
		{"launchd: a pid of 0", "darwin", "gui/501/com.example.app = {\n\tstate = running\n\tpid = 0\n}\n", 0, Details{}, true},
		{"schtasks: a task", "windows", "<Task><Settings><Enabled>true</Enabled></Settings></Task>", 0, Details{State: on}, false},
		{"schtasks: no such task", "windows", "ERROR: The system cannot find the file specified.", 1, Details{}, false},
	}
	for _, r := range rows {
		run := func(context.Context, []string) ([]byte, int, error) { return []byte(r.out), r.code, nil }
		got, err := detail(t.Context(), hostOf(r.goos, dir), p[r.goos], run)
		if (err != nil) != r.fails || got != r.want {
			t.Errorf("%s: %+v, %v; want %+v and an error: %t", r.claim, got, err, r.want, r.fails)
		}
	}
	if len(rows) != 18 {
		t.Fatalf("%d rows", len(rows))
	}
}

// TestDetailReadsEachRecordedLaunchctlPrint: each launchctl print in testdata, recorded live on a
// version of macOS, reads as its row gives it: the running job PhaseRunning with its pid, the
// KeepAlive job scheduled to spawn again PhaseFailed by its exit code 1, and the job code signing
// refused PhaseFailed with OS_REASON_CODESIGNING as its Reason; each with the path printed and
// Printed set, and PID 0 where the print has no pid line. Every recorded file has a row, and every
// row a file.
//
// What it costs when this fails: Detail's reading of the keys is not what a macOS the fleet runs
// prints, so a job that runs reads stopped, one refused reads running, or a nested block's key is
// taken for the job's.
func TestDetailReadsEachRecordedLaunchctlPrint(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := plans(dir)["darwin"]
	on := State{Installed: true, Enabled: true}
	if err := os.WriteFile(p.Files[0].Path, p.Files[0].Bytes(), 0o600); err != nil { // so the label is enabled
		t.Fatal(err)
	}
	agent := func(id, suffix string) string {
		return "/Users/someone/Library/LaunchAgents/com.example.app." + id + suffix + ".plist"
	}
	rows := map[string]Details{
		"launchctl-print-27.2.1-running.txt":         {State: on, Phase: PhaseRunning, PID: 51500, Path: agent("99f1596e9054", ""), Printed: true},
		"launchctl-print-27.2.1-spawn-scheduled.txt": {State: on, Phase: PhaseFailed, Path: agent("99f1596e9054", ".again"), Printed: true},
		"launchctl-print-27.2.1-codesigning.txt":     {State: on, Phase: PhaseFailed, Path: agent("99f1596e9054", ".copy"), Reason: "OS_REASON_CODESIGNING", Printed: true},
		"launchctl-print-26.7.2-running.txt":         {State: on, Phase: PhaseRunning, PID: 1760, Path: agent("b74002734862", ""), Printed: true},
		"launchctl-print-26.7.2-spawn-scheduled.txt": {State: on, Phase: PhaseFailed, Path: agent("b74002734862", ".again"), Printed: true},
	}
	files, err := filepath.Glob(filepath.Join("testdata", "launchctl-print-*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		out, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		want, ok := rows[filepath.Base(f)]
		if !ok {
			t.Errorf("%s is recorded and has no row", f)
			continue
		}
		delete(rows, filepath.Base(f))
		run := func(_ context.Context, argv []string) ([]byte, int, error) {
			if argv[1] == "print-disabled" {
				return disabledList(), 0, nil
			}
			return out, 0, nil
		}
		if got, err := detail(t.Context(), hostOf("darwin", dir), p, run); err != nil || got != want {
			t.Errorf("%s: %+v, %v; want %+v", f, got, err, want)
		}
	}
	for f := range rows {
		t.Errorf("the row %s has no recorded file", f)
	}
	if len(files) < 5 {
		t.Fatalf("%d recorded prints", len(files))
	}
}

// TestAUnitTheSystemDoesNotHoldIsDetailedButNotStarted: on the fake of each system, with nothing
// installed, Detail gives nothing installed, PhaseUnknown, PID 0 and no error, and Start and Restart
// each give an error.
//
// What it costs when this fails: a program that asks whether its unit runs gets an error for the
// plain answer no, or a start of a unit removed by hand reports success.
func TestAUnitTheSystemDoesNotHoldIsDetailedButNotStarted(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for goos, p := range plans(dir) {
		sys := &system{goos: goos}
		d, err := detail(t.Context(), hostOf(goos, dir), p, sys.run)
		if err != nil || d.Installed || d.Phase != PhaseUnknown || d.PID != 0 {
			t.Errorf("%s: Detail reads %+v, %v; want nothing installed, PhaseUnknown and no error", goos, d, err)
		}
		if err := start(t.Context(), hostOf(goos, dir), p, sys.run); err == nil {
			t.Errorf("%s: Start succeeded", goos)
		}
		if err := restart(t.Context(), hostOf(goos, dir), p, sys.run); err == nil {
			t.Errorf("%s: Restart succeeded", goos)
		}
	}
}

// TestARestartOfAUnitNothingHasStartedRunsIt: on the fake of each system, a unit installed and
// never started is run by Restart, with no error: on Windows the /end of a task with none running
// exits 0, as on windows-latest, and its /run follows.
//
// What it costs when this fails: a program that restarts its unit to pick up a change gets an
// error, and nothing runs, wherever the unit was not running yet.
func TestARestartOfAUnitNothingHasStartedRunsIt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for goos, p := range plans(dir) {
		sys := &system{goos: goos}
		for _, f := range p.Files {
			sys.files = append(sys.files, f.Path)
		}
		if err := install(t.Context(), hostOf(goos, dir), p, sys.run); err != nil {
			t.Fatalf("%s: install: %v", goos, err)
		}
		if err := restart(t.Context(), hostOf(goos, dir), p, sys.run); err != nil || sys.pid == 0 {
			t.Errorf("%s: Restart of a unit nothing started: %v, pid %d; want no error and a program running", goos, err, sys.pid)
		}
	}
}
