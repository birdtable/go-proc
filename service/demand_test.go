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

// demandOf is a Description of app with a socket, on demand or at login.
func demandOf(onDemand bool) Description {
	return Description{Name: "com.example.app", Argv: []string{"/usr/bin/app"}, Sockets: []string{"127.0.0.1:8080"}, OnDemand: onDemand}
}

// planned is d's plan on h.
func planned(t *testing.T, h host, d Description) Plan {
	t.Helper()
	p, err := render(h, d)
	if err != nil {
		t.Fatalf("%s: the plan of %+v: %v", h.goos, d, err)
	}
	return p
}

// linkedSystemd is a systemctl that keeps each unit of dir apart, with the links enable made of it, as
// systemd does: a unit with a link reads enabled whatever its file says, and one with none reads static
// when its file has no [Install]. It refuses to start a socket unit whose service runs.
type linkedSystemd struct {
	dir     string
	links   map[string]bool
	states  map[string]string // ActiveState; inactive where there is none
	results map[string]string // Result; success where there is none
	started int               // how often a service was started with no connection
	fails   string            // the call that exits 1, as its words after --user
	ran     []string          // each call but show, so
}

func newLinked(dir string) *linkedSystemd {
	return &linkedSystemd{dir: dir, links: map[string]bool{}, states: map[string]string{}, results: map[string]string{}}
}

func (s *linkedSystemd) state(unit string) string {
	if s.states[unit] == "" {
		return "inactive"
	}
	return s.states[unit]
}

func (s *linkedSystemd) run(_ context.Context, argv []string) ([]byte, int, error) {
	args := argv[2:] // systemctl --user
	if args[0] == "show" {
		return []byte(s.show(args[len(args)-1])), 0, nil
	}
	s.ran = append(s.ran, strings.Join(args, " "))
	if s.fails == strings.Join(args, " ") {
		return []byte("refused"), 1, nil
	}
	now := args[0] == "start" || slices.Contains(args, "--now")
	units := slices.DeleteFunc(slices.Clone(args[1:]), func(a string) bool { return a == "--now" })
	slices.SortStableFunc(units, func(a, b string) int { // a socket unit starts before its service
		return strings.Compare(filepath.Ext(b), filepath.Ext(a))
	})
	for _, unit := range units {
		switch args[0] {
		case "enable":
			body, err := os.ReadFile(filepath.Join(s.dir, unit))
			if err != nil {
				return []byte("no such unit"), 1, nil
			}
			s.links[unit] = s.links[unit] || strings.Contains(string(body), "[Install]")
		case "disable":
			delete(s.links, unit)
		case "stop":
			delete(s.states, unit)
		}
		if !now || s.state(unit) == "active" {
			continue
		}
		if stem, ok := strings.CutSuffix(unit, ".socket"); ok && s.state(stem+".service") == "active" {
			return []byte("Socket service already active, refusing"), 1, nil
		}
		if strings.HasSuffix(unit, ".service") {
			s.started++
		}
		s.states[unit] = "active"
		delete(s.results, unit)
	}
	return nil, 0, nil
}

func (s *linkedSystemd) show(unit string) string {
	load, file, result, pid := "loaded", "disabled", "success", "0"
	body, err := os.ReadFile(filepath.Join(s.dir, unit))
	switch {
	case err != nil:
		load, file = "not-found", ""
	case s.links[unit]:
		file = "enabled"
	case !strings.Contains(string(body), "[Install]"):
		file = "static"
	}
	if s.results[unit] != "" {
		result = s.results[unit]
	}
	if s.state(unit) == "active" && strings.HasSuffix(unit, ".service") {
		pid = "42"
	}
	return "LoadState=" + load + "\nUnitFileState=" + file + "\nActiveState=" + s.state(unit) + "\nSubState=x\nResult=" + result + "\nMainPID=" + pid + "\nFragmentPath=/u/" + unit + "\n"
}

// loadedLaunchd is a launchctl that holds one label: bootstrap of a plist with RunAtLoad runs its
// program, and of one without does not.
type loadedLaunchd struct {
	held, runs bool
	started    int    // how often the program was started with no connection
	ended      string // the lines a print of a job that does not run has of its last run
}

func (l *loadedLaunchd) run(_ context.Context, argv []string) ([]byte, int, error) {
	switch argv[1] {
	case "print-disabled":
		return []byte("disabled services = {\n}\n"), 0, nil
	case "bootstrap":
		body, err := os.ReadFile(argv[3])
		if err != nil || l.held {
			return []byte("Bootstrap failed: 5: Input/output error"), 5, nil
		}
		l.held = true
		if strings.Contains(string(body), "<key>RunAtLoad</key><true/>") {
			l.runs = true
			l.started++
		}
		return nil, 0, nil
	}
	if !l.held {
		return []byte("Could not find service"), 113, nil
	}
	switch argv[1] {
	case "bootout":
		l.held, l.runs = false, false
	case "kickstart":
		if !l.runs {
			l.started++
		}
		l.runs = true
	case "print":
		if l.runs {
			return []byte("x = {\n\tpath = /p.plist\n\tstate = running\n\tpid = 42\n}\n"), 0, nil
		}
		return []byte("x = {\n\tpath = /p.plist\n\tstate = not running\n" + l.ended + "}\n"), 0, nil
	}
	return nil, 0, nil
}

// TestAServiceOnDemandIsRenderedWithNothingThatStartsItButItsSocket: a Description with OnDemand renders
// as the same one without it, less the service's whole [Install] section on Linux, with the socket unit
// the same byte for byte, and less RunAtLoad on macOS, in both scopes.
//
// What it costs when this fails: the program runs from the login or the boot on, though its caller asked
// for none until someone connects, or nothing listens for it.
func TestAServiceOnDemandIsRenderedWithNothingThatStartsItButItsSocket(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"linux", "darwin"} {
		for scope, target := range map[Scope]string{User: "default.target", System: "multi-user.target"} {
			h := systemHost(goos, t.TempDir(), t.TempDir(), true)
			d := demandOf(false)
			d.Scope = scope
			want := planned(t, h, d)
			d.OnDemand = true
			got := planned(t, h, d)
			cut := "<key>RunAtLoad</key><true/>\n"
			if goos == "linux" {
				cut = "\n[Install]\nWantedBy=" + target + "\n"
			}
			body, ok := strings.CutSuffix(want.Files[0].Body, cut)
			if goos == "darwin" {
				body, ok = strings.Replace(want.Files[0].Body, cut, "", 1), strings.Contains(want.Files[0].Body, cut)
			}
			if !ok {
				t.Fatalf("%s, scope %d: the plan at login has no %q:\n%s", goos, scope, cut, want.Files[0].Body)
			}
			want.Files[0].Body = body
			if got.Name != want.Name || got.Socket != want.Socket || !slices.Equal(got.Files, want.Files) {
				t.Errorf("%s, scope %d: on demand renders\n%+v\nwant\n%+v", goos, scope, got, want)
			}
		}
	}
}

// TestOnDemandIsRefusedWithoutASocketAndWithARestart: on each system a Description with OnDemand is
// ErrUsage with no socket, with two, with RestartOnFailure and with RestartAlways, and on Windows with
// one socket and RestartNever too.
//
// What it costs when this fails: a service nothing can start is installed and reads as waiting, or
// launchd starts the program at login as it keeps it alive, or Windows drops the wish without a word.
func TestOnDemandIsRefusedWithoutASocketAndWithARestart(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"linux", "darwin", "windows"} {
		h := hostOf(goos, t.TempDir())
		for what, change := range map[string]func(*Description){
			"no socket":        func(d *Description) { d.Sockets = nil },
			"two sockets":      func(d *Description) { d.Sockets = []string{"127.0.0.1:8080", "127.0.0.1:8081"} },
			"RestartOnFailure": func(d *Description) { d.Restart = RestartOnFailure },
			"RestartAlways":    func(d *Description) { d.Restart = RestartAlways },
			"nothing wrong":    func(*Description) {},
		} {
			d := demandOf(true)
			d.Argv = storedArgv(goos)
			change(&d)
			_, err := render(h, d)
			if taken := what == "nothing wrong" && goos != "windows"; taken && err != nil || !taken && !errors.Is(err, ErrUsage) {
				t.Errorf("%s, %s: %v; want it taken: %t, and ErrUsage if not", goos, what, err, taken)
			}
		}
	}
}

// TestOnDemandIsReadFromThePlansFiles: the plan Stored gives of a service on demand is of the kind, and
// so are its files written by hand; and no plan is that has another thing to start the service, a
// socket unit that nothing enables, a socket unit of another name, no socket, or no text.
//
// What it costs when this fails: a program that kept no Description reads another state than the one
// that did, or a service of another kind that systemd answers static for reads as enabled.
func TestOnDemandIsReadFromThePlansFiles(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"linux", "darwin"} {
		h := hostOf(goos, t.TempDir())
		for _, want := range []bool{true, false} {
			p := planned(t, h, demandOf(want))
			put(t, p)
			s, err := stored(h, "com.example.app", User)
			if err != nil || onDemand(goos, p) != want || onDemand(goos, s) != want {
				t.Errorf("%s: the plan reads on demand %t and Stored's %t (%v), want %t", goos, onDemand(goos, p), onDemand(goos, s), err, want)
			}
		}
	}
	const bare, login, socket = "[Service]\nExecStart=/a\n", "[Service]\nExecStart=/a\n[Install]\nWantedBy=default.target\n", "[Socket]\nListenStream=/a\n[Install]\nWantedBy=sockets.target\n"
	file := func(name, body string) File { return File{Path: filepath.Join("/u", name), Body: body} }
	unit := func(name string, files ...File) Plan { return Plan{Name: name, Files: files} }
	plist := func(keys string) Plan {
		return Plan{Name: "app", Files: []File{{Path: "/u/app.plist", Body: "<plist><dict><key>Label</key><string>app</string>" + keys + "</dict></plist>"}}}
	}
	const listens = "<key>Sockets</key><dict/>"
	rows := []struct {
		claim, goos string
		p           Plan
		want        bool
	}{
		{"by hand", "linux", unit("app.service", file("app.service", bare), file("app.socket", socket)), true},
		{"wanted by a target", "linux", unit("app.service", file("app.service", login), file("app.socket", socket)), false},
		{"a socket unit nothing enables", "linux", unit("app.service", file("app.service", bare), file("app.socket", "[Socket]\nListenStream=/a\n")), false},
		{"a socket unit of another name", "linux", unit("app.service", file("app.service", bare), file("other.socket", socket)), false},
		{"no socket unit", "linux", unit("app.service", file("app.service", bare)), false},
		{"no text of the service", "linux", unit("app.service", file("app.service", ""), file("app.socket", socket)), false},
		{"a timer", "linux", unit("app.timer", file("app.timer", "[Timer]\nOnCalendar=daily\n"), file("app.socket", socket)), false},
		{"by hand", "darwin", plist(listens), true},
		{"a false RunAtLoad and KeepAlive", "darwin", plist(listens + "<key>RunAtLoad</key><false/><key>KeepAlive</key><false/>"), true},
		{"RunAtLoad", "darwin", plist(listens + "<key>RunAtLoad</key><true/>"), false},
		{"KeepAlive", "darwin", plist(listens + "<key>KeepAlive</key><true/>"), false},
		{"KeepAlive's conditions", "darwin", plist(listens + "<key>KeepAlive</key><dict/>"), false},
		{"no socket", "darwin", plist(""), false},
		{"no plist", "darwin", Plan{Name: "app", Files: []File{{Path: "/u/app.plist", Body: "x"}}}, false},
		{"a task", "windows", plist(listens), false},
	}
	for _, event := range startEvents() {
		rows = append(rows, struct {
			claim, goos string
			p           Plan
			want        bool
		}{event, "darwin", plist(listens + "<key>" + event + "</key><dict/>"), false})
	}
	for _, r := range rows {
		if got := onDemand(r.goos, r.p); got != r.want {
			t.Errorf("%s, %s: on demand is %t, want %t", r.goos, r.claim, got, r.want)
		}
	}
}

// TestInstallOfAServiceOnDemandListensAndRunsNothing: on the fake systemd, whatever was there before, a
// service at login that runs, rests or waits to be run again, with the same socket or none, a link left
// of one, or the service on demand itself after a Stop, Install has the socket unit enabled and active,
// no link of the service and no program run, and Query and Detail read it installed, enabled and
// waiting. A program that a connection started runs on through an Install of the same plan. The
// Description without OnDemand, installed over it, is linked and started. Each ends with what is there
// removed by Remove.
//
// What it costs when this fails: a service someone made on demand goes on starting at each login, or its
// old program holds the socket, so the next connection reaches what was replaced.
func TestInstallOfAServiceOnDemandListensAndRunsNothing(t *testing.T) {
	t.Parallel()
	const service, socket = "com.example.app.service", "com.example.app.socket"
	rows := []struct {
		claim  string
		before *Description // what was installed
		then   func(*linkedSystemd)
		runs   bool // the program runs after the Install
	}{
		{"nothing", nil, func(*linkedSystemd) {}, false},
		{"at login, running", &Description{Sockets: demandOf(false).Sockets}, func(*linkedSystemd) {}, false},
		{"at login, running, with no socket", &Description{}, func(*linkedSystemd) {}, false},
		{"at login, at rest", &Description{Sockets: demandOf(false).Sockets}, func(s *linkedSystemd) { clear(s.states) }, false},
		{"at login, waiting to be run again", &Description{Sockets: demandOf(false).Sockets}, func(s *linkedSystemd) { s.states[service] = "activating" }, false},
		{"on demand, waiting", &Description{Sockets: demandOf(true).Sockets, OnDemand: true}, func(*linkedSystemd) {}, false},
		{"on demand, running", &Description{Sockets: demandOf(true).Sockets, OnDemand: true}, func(s *linkedSystemd) { s.states[service] = "active" }, true},
		{"on demand, stopped", &Description{Sockets: demandOf(true).Sockets, OnDemand: true}, func(s *linkedSystemd) { clear(s.states) }, false},
		{"on demand, with a link left", &Description{Sockets: demandOf(true).Sockets, OnDemand: true}, func(s *linkedSystemd) { s.links[service] = true }, false},
	}
	for _, r := range rows {
		dir := t.TempDir()
		h, sys := hostOf("linux", dir), newLinked(dir)
		if r.before != nil {
			d := *r.before
			d.Name, d.Argv = demandOf(true).Name, demandOf(true).Argv
			if err := install(t.Context(), h, planned(t, h, d), sys.run); err != nil {
				t.Errorf("%s: the install before: %v", r.claim, err)
				continue
			}
			r.then(sys)
		}
		sys.started = 0
		p := planned(t, h, demandOf(true))
		if err := install(t.Context(), h, p, sys.run); err != nil {
			t.Errorf("%s: Install: %v, after %q", r.claim, err, sys.ran)
			continue
		}
		if sys.links[service] || !sys.links[socket] || sys.started != 0 || sys.state(socket) != "active" || (sys.state(service) == "active") != r.runs {
			t.Errorf("%s: Install left the links %v and the states %v and started %d programs; want the socket unit alone linked and active, no start, and the service active: %t", r.claim, sys.links, sys.states, sys.started, r.runs)
		}
		phase := PhaseWaiting
		if r.runs {
			phase = PhaseRunning
		}
		st, err := query(t.Context(), h, p, sys.run)
		d, derr := detail(t.Context(), h, p, sys.run)
		if want := (State{Installed: true, Enabled: true, Active: r.runs, ActiveKnown: true}); err != nil || derr != nil || st != want || d.State != want || d.Phase != phase {
			t.Errorf("%s: Query reads %+v, %v and Detail %+v, %v; want %+v and the phase %d", r.claim, st, err, d, derr, want, phase)
		}
		at := planned(t, h, demandOf(false))
		if err := install(t.Context(), h, at, sys.run); err != nil || !sys.links[service] || !sys.links[socket] || sys.state(service) != "active" {
			t.Errorf("%s: the Install back to at login gave %v, the links %v and the states %v; want both linked and the service active", r.claim, err, sys.links, sys.states)
		}
		if err := install(t.Context(), h, p, sys.run); err != nil {
			t.Errorf("%s: the second Install on demand: %v", r.claim, err)
		}
		if err := remove(t.Context(), h, p, sys.run); err != nil || len(sys.links) != 0 {
			t.Errorf("%s: Remove gave %v and left the links %v", r.claim, err, sys.links)
		}
	}
}

// TestAnInstallOnDemandWhoseStopFailedLeavesTheOldFile: on the fake systemd, when the service at login
// or its socket unit can't be stopped, Install on demand is an error that names the unit, with the files
// as they were and the service linked still; and once it can, the same Install ends the old program.
//
// What it costs when this fails: the next Install finds its own files there, takes the old program for
// one a connection started, and leaves it.
func TestAnInstallOnDemandWhoseStopFailedLeavesTheOldFile(t *testing.T) {
	t.Parallel()
	for _, unit := range []string{"com.example.app.service", "com.example.app.socket"} {
		dir := t.TempDir()
		h, sys := hostOf("linux", dir), newLinked(dir)
		at, p := planned(t, h, demandOf(false)), planned(t, h, demandOf(true))
		if err := install(t.Context(), h, at, sys.run); err != nil {
			t.Fatal(err)
		}
		sys.fails = "stop " + unit
		err := install(t.Context(), h, p, sys.run)
		have, rerr := os.ReadFile(at.Files[0].Path)
		if err == nil || !strings.Contains(err.Error(), unit) || rerr != nil || string(have) != at.Files[0].Body || !sys.links["com.example.app.service"] {
			t.Errorf("the stop of %s fails: Install gave %v, the links %v and the file\n%s (%v)\nwant an error that names it and all as it was", unit, err, sys.links, have, rerr)
		}
		sys.fails = ""
		if err := install(t.Context(), h, p, sys.run); err != nil || sys.state("com.example.app.service") != "inactive" {
			t.Errorf("the stop of %s works again: Install gave %v and left the service %s, want it inactive", unit, err, sys.state("com.example.app.service"))
		}
	}
}

// TestALinkLeftOfAServiceOnDemandIsNotEnabled: on the fake systemd a service on demand that systemd
// answers enabled for, as a link of it is left, reads not enabled, and so does one whose socket unit is
// disabled; and a service of its own, with no [Install] and no socket, that systemd answers static for
// reads not enabled as before.
//
// What it costs when this fails: a program is told that nothing but a connection starts its service,
// and the next login starts it; or a service nothing starts reads as enabled.
func TestALinkLeftOfAServiceOnDemandIsNotEnabled(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h, sys := hostOf("linux", dir), newLinked(dir)
	p := planned(t, h, demandOf(true))
	put(t, p)
	alone := Plan{Name: "alone.service", Files: []File{{Path: filepath.Join(dir, "alone.service"), Body: "[Service]\nExecStart=/a\n"}}}
	put(t, alone)
	for _, r := range []struct {
		claim string
		links map[string]bool
		p     Plan
		want  bool
	}{
		{"its socket unit linked", map[string]bool{"com.example.app.socket": true}, p, true},
		{"both linked", map[string]bool{"com.example.app.socket": true, "com.example.app.service": true}, p, false},
		{"neither linked", map[string]bool{}, p, false},
		{"a static service with no socket", map[string]bool{}, alone, false},
	} {
		sys.links = r.links
		st, err := query(t.Context(), h, r.p, sys.run)
		d, derr := detail(t.Context(), h, r.p, sys.run)
		if err != nil || derr != nil || !st.Installed || st.Enabled != r.want || d.State != st {
			t.Errorf("%s: Query reads %+v, %v and Detail %+v, %v; want installed and enabled: %t", r.claim, st, err, d, derr, r.want)
		}
	}
}

// TestEnableAndDisableOfAServiceOnDemandAreItsSockets: on the fake systemd Enable of a service on demand
// links its socket unit alone and starts nothing, and takes away the link of the service at login it
// takes the place of; while that one runs, or waits to be run again, Enable is ErrUsage, not ErrNoLogin,
// with the files as they were. Disable then takes the socket unit's link and stops nothing.
//
// What it costs when this fails: the service can't be set to wait from the next login on, or it is
// while its old program runs, which no later Install ends.
func TestEnableAndDisableOfAServiceOnDemandAreItsSockets(t *testing.T) {
	t.Parallel()
	const service, socket = "com.example.app.service", "com.example.app.socket"
	for _, before := range []string{"", "inactive", "active", "activating"} {
		dir := t.TempDir()
		h, sys := hostOf("linux", dir), newLinked(dir)
		at, p := planned(t, h, demandOf(false)), planned(t, h, demandOf(true))
		if before != "" {
			if err := install(t.Context(), h, at, sys.run); err != nil {
				t.Fatal(err)
			}
			sys.states = map[string]string{service: before}
		}
		sys.started = 0
		err := enable(t.Context(), h, p, sys.run)
		if before == "active" || before == "activating" {
			have, rerr := os.ReadFile(at.Files[0].Path)
			if !errors.Is(err, ErrUsage) || errors.Is(err, ErrNoLogin) || !strings.Contains(err.Error(), "Install the plan") || rerr != nil || string(have) != at.Files[0].Body {
				t.Errorf("at login and %s: Enable gave %v and left the file\n%s (%v)\nwant ErrUsage that names Install, and the file as it was", before, err, have, rerr)
			}
			continue
		}
		if err != nil || sys.links[service] || !sys.links[socket] || sys.started != 0 || sys.state(socket) != "inactive" {
			t.Errorf("before %q: Enable gave %v, the links %v and the states %v; want the socket unit alone linked and nothing started", before, err, sys.links, sys.states)
		}
		sys.states = map[string]string{service: "active", socket: "active"}
		if err := disable(t.Context(), h, p, sys.run); err != nil || len(sys.links) != 0 || sys.state(service) != "active" || sys.state(socket) != "active" {
			t.Errorf("before %q: Disable gave %v, the links %v and the states %v; want no link and both active", before, err, sys.links, sys.states)
		}
	}
}

// TestDetailTellsAServiceThatWaitsFromOneThatWasStopped: for a service on demand, by the Description's
// plan and by Stored's alike, Detail is PhaseWaiting while the system listens and no program runs,
// with how the last run failed as the Reason; PhaseRunning while it runs, whatever its socket unit is;
// PhaseStopped with nothing listening; and on Linux PhaseFailed with the socket unit's Result when that
// failed. The same answers of a service at login are not PhaseWaiting.
//
// What it costs when this fails: a person is shown a service as stopped that answers the next
// connection, or as waiting when no connection reaches it.
func TestDetailTellsAServiceThatWaitsFromOneThatWasStopped(t *testing.T) {
	t.Parallel()
	const exited, signalled = "\tlast exit code = 3\n", "\tlast exit code = (never exited)\n\tlast terminating signal = Killed: 9\n"
	for _, r := range []struct {
		claim, goos     string
		service, socket string // ActiveState and Result on Linux
		job             loadedLaunchd
		phase           Phase
		reason          string
	}{
		{"waiting", "linux", "inactive success", "active success", loadedLaunchd{}, PhaseWaiting, ""},
		{"waiting after a run that failed", "linux", "failed exit-code", "active success", loadedLaunchd{}, PhaseWaiting, "exit-code"},
		{"running", "linux", "active success", "active success", loadedLaunchd{}, PhaseRunning, ""},
		{"running with its socket stopped", "linux", "active success", "inactive success", loadedLaunchd{}, PhaseRunning, ""},
		{"stopped", "linux", "inactive success", "inactive success", loadedLaunchd{}, PhaseStopped, ""},
		{"its socket unit failed", "linux", "failed start-limit-hit", "failed service-start-limit-hit", loadedLaunchd{}, PhaseFailed, "service-start-limit-hit"},
		{"its socket between two states", "linux", "inactive success", "activating success", loadedLaunchd{}, PhaseUnknown, ""},
		{"waiting", "darwin", "", "", loadedLaunchd{held: true}, PhaseWaiting, ""},
		{"waiting after an exit code", "darwin", "", "", loadedLaunchd{held: true, ended: exited}, PhaseWaiting, "last exit code 3"},
		{"waiting after a signal", "darwin", "", "", loadedLaunchd{held: true, ended: signalled}, PhaseWaiting, "last terminating signal Killed: 9"},
		{"waiting after a reason", "darwin", "", "", loadedLaunchd{held: true, ended: exited + "\tlast exit reason = OS_REASON_CODESIGNING\n"}, PhaseWaiting, "OS_REASON_CODESIGNING"},
		{"running", "darwin", "", "", loadedLaunchd{held: true, runs: true}, PhaseRunning, ""},
		{"stopped", "darwin", "", "", loadedLaunchd{}, PhaseStopped, ""},
	} {
		dir := t.TempDir()
		h, sys := hostOf(r.goos, dir), newLinked(dir)
		run := r.job.run
		if r.goos == "linux" {
			for unit, is := range map[string]string{"com.example.app.service": r.service, "com.example.app.socket": r.socket} {
				sys.states[unit], sys.results[unit], _ = strings.Cut(is, " ")
			}
			sys.links["com.example.app.socket"] = true
			run = sys.run
		}
		p := planned(t, h, demandOf(true))
		put(t, p)
		s, err := stored(h, "com.example.app", User)
		if err != nil {
			t.Fatal(err)
		}
		got, err := detail(t.Context(), h, p, run)
		if err != nil || got.Phase != r.phase || got.Reason != r.reason || !got.Installed || !got.Enabled {
			t.Errorf("%s, %s: Detail is %+v, %v; want it installed and enabled, the phase %d and the reason %q", r.goos, r.claim, got, err, r.phase, r.reason)
		}
		if again, err := detail(t.Context(), h, s, run); err != nil || again != got {
			t.Errorf("%s, %s: Detail of Stored's plan is %+v, %v; want %+v", r.goos, r.claim, again, err, got)
		}
		at := planned(t, h, demandOf(false))
		put(t, at)
		if d, err := detail(t.Context(), h, at, run); err != nil || d.Phase == PhaseWaiting {
			t.Errorf("%s, %s: Detail of the service at login is %+v, %v; want another phase than PhaseWaiting", r.goos, r.claim, d, err)
		}
	}
}

// TestDetailOfAServiceOnDemandNeedsItsSocketUnit: on the fake systemd a service on demand whose socket
// unit systemd does not hold reads not installed and PhaseUnknown, and a show of the socket unit that
// fails, or that systemd could not load, is an error.
//
// What it costs when this fails: a service nothing listens for reads as one that waits.
func TestDetailOfAServiceOnDemandNeedsItsSocketUnit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h, sys := hostOf("linux", dir), newLinked(dir)
	p := planned(t, h, demandOf(true))
	put(t, Plan{Files: p.Files[:1]})
	if d, err := detail(t.Context(), h, p, sys.run); err != nil || d.Installed || d.Enabled || d.Phase != PhaseUnknown {
		t.Errorf("with no socket unit Detail is %+v, %v; want not installed and PhaseUnknown", d, err)
	}
	for what, answer := range map[string]struct {
		out  string
		code int
	}{"a show that fails": {"", 1}, "a file systemd could not load": {"LoadState=bad-setting\nUnitFileState=\nActiveState=inactive\nResult=success\n", 0}} {
		run := func(ctx context.Context, argv []string) ([]byte, int, error) {
			if argv[len(argv)-1] == "com.example.app.socket" {
				return []byte(answer.out), answer.code, nil
			}
			return sys.run(ctx, argv)
		}
		if d, err := detail(t.Context(), h, p, run); err == nil {
			t.Errorf("%s of the socket unit: Detail is %+v, want an error", what, d)
		}
	}
}

// TestALaunchdServiceOnDemandRunsWhenStartedAndWaitsWhenInstalled: on the fake launchd, Install of a
// service on demand has the label held and runs nothing, over one at login that runs too; Start runs it;
// after a Stop, Install of the same plan has it held again with no program run, and after another, Start
// bootstraps it and runs it. Installed at login again, it runs.
//
// What it costs when this fails: an Install starts a program that was to wait, or a stopped service
// takes no connection again until the next login.
func TestALaunchdServiceOnDemandRunsWhenStartedAndWaitsWhenInstalled(t *testing.T) {
	t.Parallel()
	h := hostOf("darwin", t.TempDir())
	at, p := planned(t, h, demandOf(false)), planned(t, h, demandOf(true))
	sys := &loadedLaunchd{}
	for i, s := range []struct {
		claim   string
		call    func(context.Context, host, Plan, Runner) error
		p       Plan
		runs    bool
		held    bool
		started int
	}{
		{"Install at login", install, at, true, true, 1},
		{"Install on demand", install, p, false, true, 1},
		{"Start", start, p, true, true, 2},
		{"Install of the same plan while it runs", install, p, true, true, 2},
		{"Stop", stop, p, false, false, 2},
		{"Install after Stop", install, p, false, true, 2},
		{"Stop again", stop, p, false, false, 2},
		{"Start after Stop", start, p, true, true, 3},
		{"Install at login again", install, at, true, true, 4},
	} {
		if err := s.call(t.Context(), h, s.p, sys.run); err != nil || sys.runs != s.runs || sys.held != s.held || sys.started != s.started {
			t.Fatalf("step %d, %s: %v, and launchd is %+v; want it held: %t, running: %t and started %d times", i, s.claim, err, *sys, s.held, s.runs, s.started)
		}
	}
}

// TestALinuxServiceOnDemandStoppedListensNoMore: on the fake systemd, Stop of a service on demand ends
// its program and its socket unit and keeps it enabled; Start has both active and runs the program, and
// so it does after the Stop.
//
// What it costs when this fails: a stopped service starts again on the next connection, or a started one
// has no socket.
func TestALinuxServiceOnDemandStoppedListensNoMore(t *testing.T) {
	t.Parallel()
	const service, socket = "com.example.app.service", "com.example.app.socket"
	dir := t.TempDir()
	h, sys := hostOf("linux", dir), newLinked(dir)
	p := planned(t, h, demandOf(true))
	for i, s := range []struct {
		claim           string
		call            func(context.Context, host, Plan, Runner) error
		service, socket string
		started         int
	}{
		{"Install", install, "inactive", "active", 0},
		{"Start", start, "active", "active", 1},
		{"Stop", stop, "inactive", "inactive", 1},
		{"Install after Stop", install, "inactive", "active", 1},
		{"Stop while it waits", stop, "inactive", "inactive", 1},
		{"Start after Stop", start, "active", "active", 2},
	} {
		if err := s.call(t.Context(), h, p, sys.run); err != nil || sys.state(service) != s.service || sys.state(socket) != s.socket || sys.started != s.started || sys.links[service] || !sys.links[socket] {
			t.Fatalf("step %d, %s: %v, the states %v, the links %v and %d starts; want the service %s, its socket unit %s and alone linked, and %d starts", i, s.claim, err, sys.states, sys.links, sys.started, s.service, s.socket, s.started)
		}
	}
}

// The units of demandOf's service on Linux.
const demandService, demandSocket = "com.example.app.service", "com.example.app.socket"

// offRig is a service on demand, installed on goos's fake, its program running or not.
type offRig struct {
	h     host
	p     Plan
	units *linkedSystemd
	job   *loadedLaunchd
	run   Runner
}

func newOffRig(t *testing.T, goos string, runs bool) offRig {
	t.Helper()
	dir := t.TempDir()
	r := offRig{h: hostOf(goos, dir), units: newLinked(dir), job: &loadedLaunchd{}}
	r.p, r.run = planned(t, r.h, demandOf(true)), r.units.run
	if goos == "darwin" {
		r.run = r.job.run
	}
	if err := install(t.Context(), r.h, r.p, r.run); err != nil {
		t.Fatalf("%s: Install: %v", goos, err)
	}
	if runs && goos == "linux" {
		r.units.states[demandService] = "active"
	}
	r.job.runs = runs && goos == "darwin"
	return r
}

// loads is whether a login has the system listen, listens whether it does now, and up whether the
// program runs.
func (r offRig) loads() bool {
	if r.h.goos == "linux" {
		return len(r.units.links) > 0
	}
	_, err := os.Lstat(r.p.Files[0].Path)
	return err == nil
}

func (r offRig) listens() bool { return r.job.held || r.units.state(demandSocket) == "active" }
func (r offRig) up() bool      { return r.job.runs || r.units.state(demandService) == "active" }

// TestAServiceOnDemandDisabledAndStoppedIsLeftWithNothingToStartIt: on the fakes of systemd and launchd,
// Disable and then Stop of a service on demand, waiting or running, Stop and then Disable, and Disable
// called again between the two, leave no link of its units and no active one on Linux, and no plist and
// no held label on macOS, with no program started. After Disable alone the system listens on, and after
// Stop alone it does not and what the next login loads is there. Enable then sets the service for the
// next login and has nothing listen, and Install has it wait, each with no program run.
//
// What it costs when this fails: a person turns a service off, and the next connection, or the first
// one after the next login, starts it again.
func TestAServiceOnDemandDisabledAndStoppedIsLeftWithNothingToStartIt(t *testing.T) {
	t.Parallel()
	type call struct {
		name string
		run  func(context.Context, host, Plan, Runner) error
	}
	off, end := call{"Disable", disable}, call{"Stop", stop}
	for _, goos := range []string{"linux", "darwin"} {
		for _, order := range [][]call{{off, end}, {end, off}, {off, off, end}} {
			for _, runs := range []bool{false, true} {
				r := newOffRig(t, goos, runs)
				h, p, run := r.h, r.p, r.run
				step, disabled, stopped := "Install", false, false
				for _, c := range order {
					step += ", " + c.name
					if err := c.run(t.Context(), h, p, run); err != nil {
						t.Errorf("%s, running %t, %s: %v", goos, runs, step, err)
					}
					disabled, stopped = disabled || c.name == off.name, stopped || c.name == end.name
					if r.loads() == disabled || r.listens() == stopped || r.up() != (runs && !stopped) {
						t.Errorf("%s, running %t, %s: a login loads it: %t, the system listens: %t, its program runs: %t; want %t, %t and %t", goos, runs, step, r.loads(), r.listens(), r.up(), !disabled, !stopped, runs && !stopped)
					}
				}
				if st, err := query(t.Context(), h, p, run); err != nil || st.Enabled || st.Active || st.Installed != (goos == "linux") {
					t.Errorf("%s, running %t, %s: Query reads %+v, %v; want it not enabled and not active, and installed on Linux alone", goos, runs, step, st, err)
				}
				if err := enable(t.Context(), h, p, run); err != nil || !r.loads() || r.listens() || r.up() {
					t.Errorf("%s, running %t, %s, Enable: %v, a login loads it: %t, the system listens: %t, its program runs: %t; want true, false and false", goos, runs, step, err, r.loads(), r.listens(), r.up())
				}
				if err := install(t.Context(), h, p, run); err != nil || !r.loads() || !r.listens() || r.up() || r.units.started+r.job.started != 0 {
					t.Errorf("%s, running %t, %s, Enable, Install: %v, a login loads it: %t, the system listens: %t, its program runs: %t; want true, true and false, and no start", goos, runs, step, err, r.loads(), r.listens(), r.up())
				}
			}
		}
	}
}

// TestAMoveOfAServiceOnDemandIsRefusedAndNamesInstall: on Linux and macOS a move from or to a service on
// demand, or between two, is ErrUsage whose text says to install the new plan, though its socket is an
// address, which Plan.Socket does not hold.
//
// What it costs when this fails: a move of a service that waits leaves it held by its old program's
// file, or the one who is refused is not told what to do in its place.
func TestAMoveOfAServiceOnDemandIsRefusedAndNamesInstall(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"linux", "darwin"} {
		h := hostOf(goos, t.TempDir())
		d := demandOf(false)
		d.Sockets = nil
		plain, demand := planned(t, h, d), planned(t, h, demandOf(true))
		for what, plans := range map[string][2]Plan{"to one": {plain, demand}, "from one": {demand, plain}, "between two": {demand, demand}} {
			if _, err := movable(h, plans[0], plans[1]); !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), "Install the new plan") {
				t.Errorf("%s, %s: %v; want ErrUsage that says to install the new plan", goos, what, err)
			}
		}
	}
}
