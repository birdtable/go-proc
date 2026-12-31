package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// loginPlans is a plan for each system that names what starts it at login, its files in dir: on
// Linux a service and its socket unit, each with an [Install] section.
func loginPlans(dir string, s Scope) map[string]Plan {
	ps := plans(dir)
	linux, windows := ps["linux"], ps["windows"]
	linux.Name = "app.service"
	linux.Files = []File{
		{Path: filepath.Join(dir, "app.service"), Body: "[Service]\nExecStart=/usr/bin/app\n\n[Install]\nWantedBy=default.target\n"},
		{Path: filepath.Join(dir, "app.socket"), Body: "[Socket]\nListenStream=/run/app.sock\n\n[Install]\nWantedBy=sockets.target\n"},
	}
	windows.Files = []File{{Body: "<Task><Triggers><LogonTrigger/></Triggers></Task>\n", UTF16: true}}
	ps["linux"], ps["windows"] = linux, windows
	for goos, p := range ps {
		p.Scope = s
		ps[goos] = p
	}
	return ps
}

// loginFake is the fake of goos' tool for a plan of scope s in dir, and an administrator's host.
func loginFake(goos, dir string, s Scope) (host, Plan, *system) {
	h, p := systemHost(goos, dir, dir, true), loginPlans(dir, s)[goos]
	sys := &system{goos: goos}
	if s == System {
		sys.session = "system"
	}
	for _, f := range p.Files {
		sys.files = append(sys.files, f.Path)
	}
	return h, p, sys
}

// TestEnableAndDisableRunTheseArgumentsAndStartAndStopNothing: on a fake of each system's tool, for a
// User plan and a System one, Enable of a plan never installed, Enable again, Disable of the unit once
// it runs, Disable again, and Enable while it runs run exactly these argv; Query then reads installed
// and enabled after each Enable, and not enabled after each Disable; and each leaves what runs, its
// pid and what systemd says is active, and what launchd holds, as it was.
//
// What it costs when this fails: an app whose user turns "start at login" off has its program stopped,
// or turns it on and has a second one started, or the setting reads as made and is not.
func TestEnableAndDisableRunTheseArgumentsAndStartAndStopNothing(t *testing.T) {
	t.Parallel()
	const props = "LoadState,UnitFileState,ActiveState"
	service, socket := []string{"systemctl", "--user", "show", "-p", props, "app.service"}, []string{"systemctl", "--user", "show", "-p", props, "app.socket"}
	reload, on := []string{"systemctl", "--user", "daemon-reload"}, []string{"systemctl", "--user", "enable", "app.service", "app.socket"}
	off := []string{"systemctl", "--user", "disable", "app.service", "app.socket"}
	lprint, ldis := []string{"launchctl", "print", "gui/501/com.example.app"}, []string{"launchctl", "print-disabled", "gui/501"}
	create, task := []string{"schtasks", "/create", "/tn", "app-sweep", "/xml", "<tmp>/task.xml", "/f"}, []string{"schtasks", "/query", "/tn", "app-sweep", "/xml"}
	want := map[string]map[string][][]string{
		"linux": {
			"enable":  {socket, service, reload, on, service, socket},
			"again":   {reload, on, service, socket},
			"disable": {service, socket, off, service, socket},
		},
		"darwin":  {"enable": {ldis, lprint, ldis}, "again": {ldis, lprint, ldis}, "disable": {lprint}},
		"windows": {"enable": {create, task}, "again": {create, task}, "disable": {task, create, task}},
	}
	steps := []struct {
		step, argv string
		enabled    bool
	}{
		{"enable", "enable", true}, {"enable again", "again", true}, {"start", "", true}, {"disable", "disable", false},
		{"disable again", "disable", false}, {"enable while it runs", "again", true},
	}
	checked := 0
	for goos, wants := range want {
		for _, scope := range []Scope{User, System} {
			dir := t.TempDir()
			h, p, sys := loginFake(goos, dir, scope)
			for _, s := range steps {
				if s.step == "start" {
					if err := start(t.Context(), h, p, sys.run); err != nil || sys.pid == 0 {
						t.Fatalf("%s, scope %d: start after enable: %v, pid %d; want the program run", goos, scope, err, sys.pid)
					}
					continue
				}
				pid, spawns, active, held := sys.pid, sys.spawns, sys.active, slices.Clone(sys.labels)
				sys.ran = nil
				call := enable
				if !s.enabled {
					call = disable
				}
				if err := call(t.Context(), h, p, sys.run); err != nil {
					t.Errorf("%s, scope %d, %s: %v", goos, scope, s.step, err)
				}
				if got := plainArgv(sys.ran); !slices.EqualFunc(got, ofScope(wants[s.argv], scope), slices.Equal) {
					t.Errorf("%s, scope %d, %s ran\n%q\nwant\n%q", goos, scope, s.step, got, ofScope(wants[s.argv], scope))
				}
				if sys.pid != pid || sys.spawns != spawns || sys.active != active || !slices.Equal(sys.labels, held) {
					t.Errorf("%s, scope %d, %s: pid %d, %d spawns, active %t, labels %q; want %d, %d, %t, %q as before", goos, scope, s.step, sys.pid, sys.spawns, sys.active, sys.labels, pid, spawns, active, held)
				}
				st, err := query(t.Context(), h, p, sys.run)
				if err != nil || !st.Installed || st.Enabled != s.enabled {
					t.Errorf("%s, scope %d, after %s Query reads %+v, %v; want installed and enabled: %t", goos, scope, s.step, st, err, s.enabled)
				}
				d, err := detail(t.Context(), h, p, sys.run)
				if err != nil || !d.Installed || d.Enabled != s.enabled {
					t.Errorf("%s, scope %d, after %s Detail reads %+v, %v; want installed and enabled: %t", goos, scope, s.step, d, err, s.enabled)
				}
				checked++
			}
		}
	}
	if checked != 30 {
		t.Fatalf("checked %d steps, want 30", checked)
	}
}

// plainArgv is ran with the path of a task's XML, which is new each time, as <tmp>/task.xml.
func plainArgv(ran [][]string) [][]string {
	var out [][]string
	for _, argv := range ran {
		argv = slices.Clone(argv)
		for i := range argv {
			if taskXML(argv[i]) {
				argv[i] = "<tmp>/task.xml"
			}
		}
		out = append(out, argv)
	}
	return out
}

// ofScope is the argv of a User plan as a plan of scope s has it.
func ofScope(argvs [][]string, s Scope) [][]string {
	if s == User {
		return argvs
	}
	var out [][]string
	for _, argv := range argvs {
		argv = slices.DeleteFunc(slices.Clone(argv), func(a string) bool { return a == "--user" })
		for i := range argv {
			argv[i] = strings.Replace(argv[i], "gui/501", "system", 1)
		}
		out = append(out, argv)
	}
	return out
}

// TestAPlanWithNothingToStartItAtLoginIsRefusedByName: Enable of a Linux plan whose unit, or whose
// socket unit, names no target and no alias in [Install], and Enable and Disable of a Windows task with
// no trigger, or with one that is not at login or boot, is an error that matches ErrNoLogin and
// ErrUsage, with nothing written or run. No other refusal matches ErrNoLogin. A
// unit whose [Install] names an alias or a RequiredBy is taken.
//
// What it costs when this fails: a caller is told a unit starts at login that nothing will start, or a
// task that fires every hour stops firing when its login setting is turned off.
func TestAPlanWithNothingToStartItAtLoginIsRefusedByName(t *testing.T) {
	t.Parallel()
	const (
		wanted   = "[Service]\nExecStart=/usr/bin/app\n[Install]\nWantedBy=default.target\n"
		listens  = "[Socket]\nListenStream=/run/app.sock\n"
		logon    = "<LogonTrigger><Enabled>true</Enabled></LogonTrigger>"
		calendar = "<CalendarTrigger><Enabled>true</Enabled></CalendarTrigger>"
	)
	rows := []struct {
		claim, goos string
		bodies      []string // on Linux app.service, then app.socket
		taken       bool
	}{
		{"a service with no [Install]", "linux", []string{"[Service]\nExecStart=/usr/bin/app\n"}, false},
		{"a WantedBy= in another section", "linux", []string{"[Service]\nExecStart=/usr/bin/app\nWantedBy=default.target\n"}, false},
		{"an [Install] with an empty WantedBy=", "linux", []string{"[Service]\nExecStart=/usr/bin/app\n[Install]\nWantedBy=\n"}, false},
		{"an [Install] that names only Also=", "linux", []string{"[Service]\nExecStart=/usr/bin/app\n[Install]\nAlso=other.service\n"}, false},
		{"a socket unit with no [Install]", "linux", []string{wanted, listens}, false},
		{"an [Install] with RequiredBy=", "linux", []string{strings.Replace(wanted, "WantedBy", "RequiredBy", 1)}, true},
		{"an [Install] with Alias=", "linux", []string{strings.Replace(wanted, "WantedBy=default.target", "Alias=web.service", 1)}, true},
		{"a task with no trigger", "windows", []string{"<Task/>"}, false},
		{"a task with an empty Triggers", "windows", []string{"<Task><Triggers></Triggers></Task>"}, false},
		{"a task by the calendar", "windows", []string{"<Task><Triggers>" + calendar + "</Triggers></Task>"}, false},
		{"a task at login and by the calendar", "windows", []string{"<Task><Triggers>" + logon + calendar + "</Triggers></Task>"}, false},
		{"a task at boot", "windows", []string{"<Task><Triggers><BootTrigger/></Triggers></Task>"}, true},
	}
	for _, r := range rows {
		dir := t.TempDir()
		h, p, sys := loginFake(r.goos, dir, User)
		p.Files = p.Files[:len(r.bodies)]
		sys.files = sys.files[:len(r.bodies)]
		for i, body := range r.bodies {
			p.Files[i].Body = body
		}
		calls := map[string]error{"enable": enable(t.Context(), h, p, sys.run)}
		if r.goos == "windows" {
			calls["disable"] = disable(t.Context(), h, p, sys.run)
		}
		for call, err := range calls {
			if r.taken && err != nil {
				t.Errorf("%s: %s: %v, want it taken", r.claim, call, err)
			}
			if !r.taken && (!errors.Is(err, ErrNoLogin) || !errors.Is(err, ErrUsage)) {
				t.Errorf("%s: %s: %v, want an error that matches ErrNoLogin and ErrUsage", r.claim, call, err)
			}
		}
		if left, err := os.ReadDir(dir); !r.taken && (len(sys.ran) != 0 || err != nil || len(left) != 0) {
			t.Errorf("%s: the refusal ran %q and left %v (%v)", r.claim, sys.ran, left, err)
		}
	}
	h, p, sys := loginFake("linux", t.TempDir(), User)
	p.Name = "-app"
	if err := enable(t.Context(), h, p, sys.run); !errors.Is(err, ErrUsage) || errors.Is(err, ErrNoLogin) {
		t.Errorf("a name the tool would read as an option: %v, want ErrUsage and not ErrNoLogin", err)
	}
	if len(rows) != 12 {
		t.Fatalf("%d rows", len(rows))
	}
}

// TestEnableRefusesAChangeThatWouldNeedAStopAndTakesItOnceNothingRuns: on Linux Enable of a plan whose
// socket unit's file changed, and of one that no longer names it, while the service or the socket
// runs, and on macOS of a plan whose plist is not the one on disk, of a label launchd holds, is an
// ErrUsage refusal that names Install, with each file as it was and nothing run but questions. Once
// nothing runs, each is taken: the new file is on disk, the socket unit no longer named is gone, and
// nothing was started.
//
// What it costs when this fails: Enable writes the new file beside the old program, the next Install
// finds it unchanged, and the old program, or the old socket, stays until the next login.
func TestEnableRefusesAChangeThatWouldNeedAStopAndTakesItOnceNothingRuns(t *testing.T) {
	t.Parallel()
	rows := []struct {
		claim, goos string
		change      func(p Plan) Plan
	}{
		{"a changed socket unit", "linux", func(p Plan) Plan {
			p.Files = []File{p.Files[0], {Path: p.Files[1].Path, Body: strings.Replace(p.Files[1].Body, "app.sock", "new.sock", 1)}}
			return p
		}},
		{"a socket unit no longer named", "linux", func(p Plan) Plan { p.Files = p.Files[:1]; return p }},
		{"a changed plist", "darwin", func(p Plan) Plan {
			p.Files = []File{{Path: p.Files[0].Path, Body: strings.Replace(p.Files[0].Body, "/usr/bin/true", "/usr/bin/false", 1)}}
			return p
		}},
	}
	for _, r := range rows {
		dir := t.TempDir()
		h, p, sys := loginFake(r.goos, dir, User)
		var ran [][]string
		tool := sys.run
		f := &socketUnitFake{sys: sys, unit: "app.socket"}
		if r.goos == "linux" {
			f.path = p.Files[1].Path
			tool = f.run
		}
		run := func(ctx context.Context, argv []string) ([]byte, int, error) {
			ran = append(ran, slices.Clone(argv))
			return tool(ctx, argv)
		}
		if err := install(t.Context(), h, p, run); err != nil {
			t.Fatalf("%s: the install: %v", r.claim, err)
		}
		changed := r.change(p)
		ran = nil
		err := enable(t.Context(), h, changed, run)
		if !errors.Is(err, ErrUsage) || errors.Is(err, ErrNoLogin) || !strings.Contains(err.Error(), "Install the plan") {
			t.Errorf("%s, while it runs: %v, want an ErrUsage refusal that names Install", r.claim, err)
		}
		for _, f := range p.Files {
			if b, err := os.ReadFile(f.Path); err != nil || string(b) != f.Body {
				t.Errorf("%s, while it runs: %s holds %q (%v), want it as it was", r.claim, f.Path, b, err)
			}
		}
		for _, argv := range ran {
			if !slices.Contains(argv, "show") && !slices.Contains([]string{"print", "print-disabled"}, argv[1]) {
				t.Errorf("%s, while it runs: the refusal ran %q", r.claim, argv)
			}
		}
		if len(ran) == 0 {
			t.Errorf("%s, while it runs: refused with nothing asked", r.claim)
		}

		if err := stop(t.Context(), h, p, run); err != nil {
			t.Fatalf("%s: the stop: %v", r.claim, err)
		}
		sys.files = sys.files[:len(changed.Files)]
		if err := enable(t.Context(), h, changed, run); err != nil {
			t.Errorf("%s, once stopped: %v, want it taken", r.claim, err)
		}
		if sys.active || f.active || sys.pid != 0 || len(sys.labels) != 0 {
			t.Errorf("%s, once stopped: active %t, its socket %t, pid %d, labels %q; want nothing started", r.claim, sys.active, f.active, sys.pid, sys.labels)
		}
		var names []string
		for _, f := range changed.Files {
			names = append(names, filepath.Base(f.Path))
			if b, err := os.ReadFile(f.Path); err != nil || string(b) != f.Body {
				t.Errorf("%s, once stopped: %s holds %q (%v), want the plan's", r.claim, f.Path, b, err)
			}
		}
		left, err := os.ReadDir(dir)
		if err != nil || len(left) != len(names) {
			t.Errorf("%s, once stopped: the folder holds %v (%v), want %q alone", r.claim, left, err, names)
		}
	}
}

// TestDisableTakesWhatIsThereAndTheSocketAnEarlierPlanLeft: Disable of a plan that is not installed
// is no error on each system, asks and changes nothing, and writes no file. On Linux, a Disable by a
// plan that no longer names the socket unit an earlier one left, disables it in the one command that
// disables the service, stops neither, and keeps its file.
//
// What it costs when this fails: turning the setting off twice is an error, or a service reads not
// enabled and is started at the next login by the socket left enabled beside it.
func TestDisableTakesWhatIsThereAndTheSocketAnEarlierPlanLeft(t *testing.T) {
	t.Parallel()
	for goos, asked := range map[string]int{"linux": 2, "darwin": 1, "windows": 1} {
		dir := t.TempDir()
		h, p, sys := loginFake(goos, dir, User)
		if err := disable(t.Context(), h, p, sys.run); err != nil {
			t.Errorf("%s: a plan that is not installed: %v, want no error", goos, err)
		}
		if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
			t.Errorf("%s: a plan that is not installed: the folder holds %v (%v)", goos, left, err)
		}
		for _, argv := range sys.ran {
			if !slices.Contains([]string{"print", "/query"}, argv[1]) && !slices.Contains(argv, "show") {
				t.Errorf("%s: a plan that is not installed: ran %q", goos, argv)
			}
		}
		if len(sys.ran) != asked {
			t.Errorf("%s: a plan that is not installed: ran %q, want %d questions", goos, sys.ran, asked)
		}
	}

	dir := t.TempDir()
	h, p, sys := loginFake("linux", dir, User)
	f := &socketUnitFake{sys: sys, unit: "app.socket", path: p.Files[1].Path}
	if err := install(t.Context(), h, p, f.run); err != nil {
		t.Fatal(err)
	}
	without := p
	without.Files = p.Files[:1]
	f.ran = nil
	if err := disable(t.Context(), h, without, f.run); err != nil {
		t.Errorf("a plan that no longer names its socket unit: %v", err)
	}
	if f.enabled || sys.enabled || !f.active || !sys.active {
		t.Errorf("a plan that no longer names its socket unit: the socket is enabled %t, active %t, the service %t, %t; want each not enabled and active", f.enabled, f.active, sys.enabled, sys.active)
	}
	if !slices.ContainsFunc(f.ran, eq([]string{"systemctl", "--user", "disable", "app.service", "app.socket"})) {
		t.Errorf("a plan that no longer names its socket unit ran %q, want one disable of both", f.ran)
	}
	if _, err := os.Lstat(f.path); err != nil {
		t.Errorf("a plan that no longer names its socket unit: its file is gone: %v", err)
	}
}

// TestAnEnableOrDisableTheToolDoesNotAnswerForIsAnError: a call whose every command exits 0, after
// which the tool answers what was not asked for, is an error that says what it answers; so is one
// whose command exits non-zero.
//
// What it costs when this fails: a settings page shows "starts at login" as set where it is not.
func TestAnEnableOrDisableTheToolDoesNotAnswerForIsAnError(t *testing.T) {
	t.Parallel()
	const linuxOn, linuxOff = "LoadState=loaded\nUnitFileState=enabled\nActiveState=inactive\n", "LoadState=loaded\nUnitFileState=disabled\nActiveState=inactive\n"
	const taskOn, taskOff = "<Task><Triggers><LogonTrigger/></Triggers></Task>", "<Task><Triggers><LogonTrigger><Enabled>false</Enabled></LogonTrigger></Triggers></Task>"
	rows := []struct {
		claim, goos string
		call        func(context.Context, host, Plan, Runner) error
		answer      string
		code        int // of every command but a question
		want        string
	}{
		{"enable, still disabled", "linux", enable, linuxOff, 0, "enabled: false"},
		{"enable, exit 1", "linux", enable, linuxOff, 1, "exited 1"},
		{"disable, still enabled", "linux", disable, linuxOn, 0, "still answers that app.service is enabled"},
		{"disable, exit 1", "linux", disable, linuxOn, 1, "exited 1"},
		{"enable, its trigger off", "windows", enable, taskOff, 0, "enabled: false"},
		{"enable, exit 1", "windows", enable, taskOff, 1, "exited 1"},
		{"disable, its trigger on", "windows", disable, taskOn, 0, "still answers that app-sweep is enabled"},
		{"disable, exit 1", "windows", disable, taskOn, 1, "exited 1"},
	}
	for _, r := range rows {
		h, p, _ := loginFake(r.goos, t.TempDir(), User)
		run := func(_ context.Context, argv []string) ([]byte, int, error) {
			if slices.Contains(argv, "show") || slices.Contains(argv, "/query") {
				return []byte(r.answer), 0, nil
			}
			return nil, r.code, nil
		}
		if err := r.call(t.Context(), h, p, run); err == nil || !strings.Contains(err.Error(), r.want) {
			t.Errorf("%s: %v, want an error that says %q", r.claim, err, r.want)
		}
	}
	if len(rows) != 8 {
		t.Fatalf("%d rows", len(rows))
	}
}

// TestAMacOSLabelDisabledWhileItRunsIsStoppedRemovedAndInstalledByItsName: on the fake of macOS, a
// label that runs and was disabled, so that its plist is gone, is booted out by its name by Stop and
// by Remove; after that Stop Query reads nothing installed, and Start is an error that names Install;
// and an Install of it boots it out and bootstraps it.
//
// What it costs when this fails: a program that no longer starts at login cannot be stopped, or a
// Start after its stop fails with no word on what to do.
func TestAMacOSLabelDisabledWhileItRunsIsStoppedRemovedAndInstalledByItsName(t *testing.T) {
	t.Parallel()
	running := func(t *testing.T) (host, Plan, *system) {
		t.Helper()
		h, p, sys := loginFake("darwin", t.TempDir(), User)
		if err := install(t.Context(), h, p, sys.run); err != nil {
			t.Fatal(err)
		}
		if err := start(t.Context(), h, p, sys.run); err != nil {
			t.Fatal(err)
		}
		if err := disable(t.Context(), h, p, sys.run); err != nil {
			t.Fatal(err)
		}
		sys.ran = nil
		return h, p, sys
	}
	bootout := []string{"launchctl", "bootout", "gui/501/com.example.app"}

	h, p, sys := running(t)
	if d, err := detail(t.Context(), h, p, sys.run); err != nil || d.Phase != PhaseRunning || !d.Installed || d.Enabled {
		t.Errorf("after Disable of a label that runs Detail reads %+v (%v), want it running, installed and not enabled", d, err)
	}
	if err := stop(t.Context(), h, p, sys.run); err != nil || !slices.ContainsFunc(sys.ran, eq(bootout)) || len(sys.labels) != 0 {
		t.Errorf("Stop after Disable: %v, ran %q, labels %q; want the label booted out by its name", err, sys.ran, sys.labels)
	}
	if st, err := query(t.Context(), h, p, sys.run); err != nil || st != (State{}) {
		t.Errorf("Query after that Stop reads %+v (%v), want nothing installed", st, err)
	}
	if err := start(t.Context(), h, p, sys.run); err == nil || !strings.Contains(err.Error(), "Install the plan") {
		t.Errorf("Start after that Stop: %v, want an error that names Install", err)
	}

	h, p, sys = running(t)
	if err := remove(t.Context(), h, p, sys.run); err != nil || !slices.ContainsFunc(sys.ran, eq(bootout)) || len(sys.labels) != 0 {
		t.Errorf("Remove after Disable: %v, ran %q, labels %q; want the label booted out by its name", err, sys.ran, sys.labels)
	}

	h, p, sys = running(t)
	if err := install(t.Context(), h, p, sys.run); err != nil || !slices.ContainsFunc(sys.ran, eq(bootout)) || !slices.Equal(sys.labels, []string{p.Name}) {
		t.Errorf("Install after Disable: %v, ran %q, labels %q; want the label booted out and bootstrapped", err, sys.ran, sys.labels)
	}
}

// TestEachTriggerIsSetInTheTasksOwnXML: each trigger of a task is given one Enabled as its first
// element, in place of any it holds, by its own namespace prefix, and with an end tag where it closed
// itself; every other byte of the task, an Enabled that is not a trigger's own among them, is as it
// was, and the task reads back as set.
//
// What it costs when this fails: Task Scheduler refuses the task, or takes one whose setting, command
// or account is not the plan's.
func TestEachTriggerIsSetInTheTasksOwnXML(t *testing.T) {
	t.Parallel()
	rows := []struct{ claim, body, want string }{
		{"a tag that closes itself", "<Task><Triggers><LogonTrigger /></Triggers></Task>",
			"<Task><Triggers><LogonTrigger ><Enabled>#</Enabled></LogonTrigger></Triggers></Task>"},
		{"one with an Enabled after another element", "<Task><Triggers>\r\n  <LogonTrigger id=\"a/>b\">\r\n    <UserId>é</UserId><Enabled>true</Enabled>\r\n  </LogonTrigger></Triggers></Task>\r\n",
			"<Task><Triggers>\r\n  <LogonTrigger id=\"a/>b\"><Enabled>#</Enabled>\r\n    <UserId>é</UserId>\r\n  </LogonTrigger></Triggers></Task>\r\n"},
		{"two, and the Settings' own Enabled", "<Task><Triggers><BootTrigger><Enabled/></BootTrigger><LogonTrigger></LogonTrigger></Triggers><Settings><Enabled>true</Enabled></Settings></Task>",
			"<Task><Triggers><BootTrigger><Enabled>#</Enabled></BootTrigger><LogonTrigger><Enabled>#</Enabled></LogonTrigger></Triggers><Settings><Enabled>true</Enabled></Settings></Task>"},
		{"a namespace prefix, a comment and a declaration", `<?xml version="1.0" encoding="UTF-16"?><t:Task xmlns:t="u"><!-- <LogonTrigger/> --><t:Triggers><t:LogonTrigger/></t:Triggers></t:Task>`,
			`<?xml version="1.0" encoding="UTF-16"?><t:Task xmlns:t="u"><!-- <LogonTrigger/> --><t:Triggers><t:LogonTrigger><t:Enabled>#</t:Enabled></t:LogonTrigger></t:Triggers></t:Task>`},
	}
	for _, r := range rows {
		for _, on := range []bool{true, false} {
			p, err := triggered(Plan{Name: "app", Files: []File{{Body: r.body, UTF16: true}}}, on)
			if err != nil {
				t.Errorf("%s: %v", r.claim, err)
				continue
			}
			value := "false"
			if on {
				value = "true"
			}
			if want := strings.ReplaceAll(r.want, "#", value); p.Files[0].Body != want || !p.Files[0].UTF16 {
				t.Errorf("%s, on %t:\n%s\nwant\n%s", r.claim, on, p.Files[0].Body, want)
			}
			// Task Scheduler keeps no comment of the task it is given.
			p.Files[0].Body = strings.Replace(p.Files[0].Body, "<!-- <LogonTrigger/> -->", "", 1)
			if st, err := readTask(p.Files[0].Bytes()); err != nil || st.Enabled != on {
				t.Errorf("%s, on %t: the task reads %+v (%v)", r.claim, on, st, err)
			}
		}
	}
	d := Description{Name: "app", Argv: []string{`C:\app\app.exe`}}
	plan, err := render(hostOf("windows"), d)
	if err != nil {
		t.Fatal(err)
	}
	if off, err := triggered(plan, false); err != nil || strings.Count(off.Files[0].Body, "<Enabled>false</Enabled>") != 1 {
		t.Errorf("a Description's own task, off: %v\n%+v", err, off.Files)
	}
	if len(rows) != 4 {
		t.Fatalf("%d rows", len(rows))
	}
}
