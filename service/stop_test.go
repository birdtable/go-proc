package service

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestAStopEndsTheProgramAndKeepsTheUnitSoStartRunsItAgain: on the fake of each system, a unit
// installed and running is stopped by systemctl --user stop of the timer and its service on Linux, so
// a run in flight ends too, launchctl print, bootout of the label and print again on macOS, and
// schtasks /end on Windows, and its program no longer runs. A
// Stop again succeeds, on macOS with the print alone. Query then reads it installed and enabled, on
// Linux not active, and Detail reads PhaseStopped with no pid on Linux and macOS; the plist is on
// disk as the plan wrote it. Start runs the program again: on macOS its kickstart meets a label
// launchd does not hold, so the plist is bootstrapped and the kickstart run once more. Restart of a
// stopped unit runs it too, on macOS by the same bootstrap.
//
// What it costs when this fails: a stopped unit is removed, so a program that stops its service
// for a while must install it again; a KeepAlive job is run again by launchd the moment it is
// stopped; a stopped unit reads as not installed; or Start and Restart fail on a unit Stop left.
func TestAStopEndsTheProgramAndKeepsTheUnitSoStartRunsItAgain(t *testing.T) {
	t.Parallel()
	ctl := func(args ...string) []string { return append([]string{"systemctl", "--user"}, args...) }
	label := "gui/501/com.example.app"
	lprint, ldis := []string{"launchctl", "print", label}, []string{"launchctl", "print-disabled", "gui/501"}
	kick := []string{"launchctl", "kickstart", label}
	hard := []string{"launchctl", "kickstart", "-k", label}
	boot := []string{"launchctl", "bootstrap", "gui/501", "<dir>/com.example.app.plist"}
	end := []string{"schtasks", "/end", "/tn", "app-sweep"}
	task := []string{"schtasks", "/query", "/tn", "app-sweep", "/xml"}
	steps := []string{"stop", "stop again", "query", "detail", "start", "stop for the restart", "restart"}
	want := map[string]map[string][][]string{
		"linux": {
			"stop":                 {ctl("stop", "app.timer", "app.service")},
			"stop again":           {ctl("stop", "app.timer", "app.service")},
			"query":                {ctl("show", "-p", "LoadState,UnitFileState,ActiveState", "app.timer")},
			"detail":               {ctl("show", "-p", "LoadState,UnitFileState,ActiveState,SubState,Result,MainPID,FragmentPath", "app.timer")},
			"start":                {ctl("start", "app.timer")},
			"stop for the restart": {ctl("stop", "app.timer", "app.service")},
			"restart":              {ctl("restart", "app.timer")},
		},
		"darwin": {
			"stop":                 {lprint, {"launchctl", "bootout", label}, lprint},
			"stop again":           {lprint},
			"query":                {lprint, ldis},
			"detail":               {lprint, ldis},
			"start":                {kick, boot, kick},
			"stop for the restart": {lprint, {"launchctl", "bootout", label}, lprint},
			"restart":              {hard, boot, hard, lprint},
		},
		"windows": {
			"stop":                 {end},
			"stop again":           {end},
			"query":                {task},
			"detail":               {task},
			"start":                {{"schtasks", "/run", "/tn", "app-sweep"}},
			"stop for the restart": {end},
			"restart":              {end, {"schtasks", "/run", "/tn", "app-sweep"}},
		},
	}
	for goos, wants := range want {
		dir := t.TempDir()
		h, p := hostOf(goos, dir), plans(dir)[goos]
		sys := &system{goos: goos}
		for _, f := range p.Files {
			sys.files = append(sys.files, f.Path)
		}
		if err := install(t.Context(), h, p, sys.run); err != nil {
			t.Fatalf("%s: install: %v", goos, err)
		}
		// Restart, as the fake systemd's enable --now marks the unit active with no program.
		if err := restart(t.Context(), h, p, sys.run); err != nil || sys.pid == 0 {
			t.Fatalf("%s: restart: %v, pid %d", goos, err, sys.pid)
		}
		for _, step := range steps {
			sys.ran = nil
			if err := stopStep(t, goos, step, h, p, sys); err != nil {
				t.Errorf("%s, %s: %v", goos, step, err)
			}
			got := slices.Clone(sys.ran)
			for i := range got {
				got[i] = slices.Clone(got[i])
				for j := range got[i] {
					got[i][j] = strings.Replace(got[i][j], dir+string(filepath.Separator), "<dir>/", 1)
				}
			}
			if !slices.EqualFunc(got, wants[step], slices.Equal) {
				t.Errorf("%s, %s ran\n%q\nwant\n%q", goos, step, got, wants[step])
			}
			for _, f := range p.Files {
				if b, err := os.ReadFile(f.Path); goos != "windows" && !bytes.Equal(b, f.Bytes()) {
					t.Errorf("%s, %s: %s holds %q (%v), want the plan's file", goos, step, f.Path, b, err)
				}
			}
		}
	}
}

// stopStep runs one step of TestAStopEndsTheProgramAndKeepsTheUnitSoStartRunsItAgain on sys, the
// fake of goos, checks what the step reads, and gives the step's error.
func stopStep(t *testing.T, goos, step string, h host, p Plan, sys *system) error {
	t.Helper()
	var err error
	switch step {
	case "stop", "stop again", "stop for the restart":
		if err = stop(t.Context(), h, p, sys.run); err == nil && sys.pid != 0 {
			t.Errorf("%s, %s: the program %d still runs", goos, step, sys.pid)
		}
	case "query":
		var st State
		st, err = query(t.Context(), h, p, sys.run)
		if !st.Installed || !st.Enabled || st.Active || st.ActiveKnown != (goos == "linux") {
			t.Errorf("%s: Query of the stopped unit reads %+v; want installed, enabled and not active", goos, st)
		}
	case "detail":
		var d Details
		d, err = detail(t.Context(), h, p, sys.run)
		phase := PhaseStopped
		if goos == "windows" {
			phase = PhaseUnknown
		}
		if !d.Installed || !d.Enabled || d.Phase != phase || d.PID != 0 || d.Printed {
			t.Errorf("%s: Detail of the stopped unit reads %+v; want installed, enabled, phase %d, no pid and not Printed", goos, d, phase)
		}
	case "start", "restart":
		if step == "start" {
			err = start(t.Context(), h, p, sys.run)
		} else {
			err = restart(t.Context(), h, p, sys.run)
		}
		if err == nil && sys.pid == 0 {
			t.Errorf("%s, %s of the stopped unit: no program runs", goos, step)
		}
	}
	return err
}

// TestAStopOfAHeldLabelWhosePlistIsNotThePlansBootsNothingOut: on the fake of macOS, a unit
// installed and running, then a plan of the same label whose plist is not the one on disk (its
// program changed): Stop of that plan is an error that names Install and says the plist is not the
// plan's, not that none is on disk, and runs no bootout. Start of the plan then runs the label, and
// Query reads it installed.
//
// What it costs when this fails: Stop boots the label out and answers nil, and then Start, Restart
// and Stop are errors and Query reads nothing installed, while launchd loads the old plist again at
// the next login, so a caller that removes nothing has the old program run again.
func TestAStopOfAHeldLabelWhosePlistIsNotThePlansBootsNothingOut(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h, p := hostOf("darwin", dir), plans(dir)["darwin"]
	sys := &system{goos: "darwin", files: []string{p.Files[0].Path}}
	if err := install(t.Context(), h, p, sys.run); err != nil {
		t.Fatalf("install: %v", err)
	}
	if err := restart(t.Context(), h, p, sys.run); err != nil || sys.pid == 0 {
		t.Fatalf("restart: %v, pid %d", err, sys.pid)
	}
	other := p
	other.Files = []File{{Path: p.Files[0].Path, Body: strings.Replace(p.Files[0].Body, "/usr/bin/true", "/usr/bin/false", 1)}}
	if other.Files[0].Body == p.Files[0].Body {
		t.Fatal("the other plan's plist is the plan's")
	}
	sys.ran = nil
	err := stop(t.Context(), h, other, sys.run)
	if err == nil || !strings.Contains(err.Error(), "Install") || !strings.Contains(err.Error(), "not the plan's") || strings.Contains(err.Error(), "no plist") {
		t.Errorf("Stop of a held label whose plist is not the plan's: %v; want an error that names Install and says the plist is not the plan's", err)
	}
	for _, argv := range sys.ran {
		if argv[1] == "bootout" {
			t.Errorf("Stop of a held label whose plist is not the plan's ran %q", argv)
		}
	}
	if err := start(t.Context(), h, other, sys.run); err != nil || sys.pid == 0 {
		t.Errorf("Start after that Stop: %v, pid %d; want the label run", err, sys.pid)
	}
	if st, err := query(t.Context(), h, other, sys.run); err != nil || !st.Installed {
		t.Errorf("Query after that Stop reads %+v (%v); want installed", st, err)
	}
}

// TestAStopOfAUnitNotInstalledIsAnErrorAndAnotherPlistIsNotStarted: on the fake of each system,
// with nothing installed, Stop is the error Start is: the tool's exit, 5 from systemctl and 1 from
// schtasks, and on macOS launchctl's 113 with launchd holding no label of the plan's and no plist of
// it on disk, never bootout's own 3. On macOS, a plist at the plan's path that
// launchd does not hold and whose bytes are not the plan's is no unit of the plan's: Stop, Start
// and Restart are each an error naming the label, Query reads nothing installed, Detail nothing
// installed and PhaseUnknown, and no bootstrap is run.
//
// What it costs when this fails: a program stops a unit it never installed and reads success, or a
// Start bootstraps whatever plist another program left at the path and runs its program as the
// caller's service.
func TestAStopOfAUnitNotInstalledIsAnErrorAndAnotherPlistIsNotStarted(t *testing.T) {
	t.Parallel()
	// exited is an error's words from " exited " to the tool's own text: the exit, and on macOS
	// that launchd holds no label of the plan's and no plist of it is on disk.
	exited := func(err error) string {
		if err == nil {
			return "no error"
		}
		_, after, _ := strings.Cut(err.Error(), " exited ")
		code, _, _ := strings.Cut(after, ":")
		return code
	}
	want := map[string]string{"linux": "5", "windows": "1", "darwin": "113, as launchd holds no com.example.app and no plist of the plan's is on disk"}
	empty := t.TempDir()
	for goos, p := range plans(empty) {
		h := hostOf(goos, empty)
		sys := &system{goos: goos}
		serr, aerr := stop(t.Context(), h, p, sys.run), start(t.Context(), h, p, sys.run)
		if exited(serr) != want[goos] || exited(aerr) != want[goos] {
			t.Errorf("%s: of a unit the system does not hold, Stop gives %v and Start %v; want each to have exited %s", goos, serr, aerr, want[goos])
		}
	}
	dir := t.TempDir()
	h, p := hostOf("darwin", dir), plans(dir)["darwin"]
	other := strings.Replace(p.Files[0].Body, "/usr/bin/true", "/usr/bin/false", 1)
	if other == p.Files[0].Body {
		t.Fatal("the other plist is the plan's")
	}
	if err := os.WriteFile(p.Files[0].Path, []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	sys := &system{goos: "darwin"}
	for name, err := range map[string]error{"Stop": stop(t.Context(), h, p, sys.run), "Start": start(t.Context(), h, p, sys.run), "Restart": restart(t.Context(), h, p, sys.run)} {
		if err == nil || !strings.Contains(err.Error(), p.Name) {
			t.Errorf("%s with another plist at the plan's path: %v, want an error naming %s", name, err, p.Name)
		}
	}
	st, qerr := query(t.Context(), h, p, sys.run)
	d, derr := detail(t.Context(), h, p, sys.run)
	if qerr != nil || derr != nil || st.Installed || d.Installed || d.Phase != PhaseUnknown {
		t.Errorf("with another plist at the plan's path Query reads %+v (%v) and Detail %+v (%v); want nothing installed", st, qerr, d, derr)
	}
	for _, argv := range sys.ran {
		if argv[1] == "bootstrap" {
			t.Errorf("another plist at the plan's path was bootstrapped: %q", argv)
		}
	}
}
