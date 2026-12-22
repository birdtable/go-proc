package service

import (
	"context"
	"encoding/xml"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coreos/go-systemd/v22/unit"
)

// plistNode is one element of a plist, read whole.
type plistNode struct {
	XMLName xml.Name
	Text    string      `xml:",chardata"`
	Nodes   []plistNode `xml:",any"`
}

// dict is a plist dict's values by key.
func (n plistNode) dict() map[string]plistNode {
	out := map[string]plistNode{}
	for i := 0; i+1 < len(n.Nodes); i += 2 {
		out[n.Nodes[i].Text] = n.Nodes[i+1]
	}
	return out
}

// unitValues are a unit's values of section.name.
func unitValues(t *testing.T, body string) map[string][]string {
	t.Helper()
	opts, err := unit.DeserializeOptions(strings.NewReader(body))
	if err != nil {
		t.Fatalf("the unit\n%s\nis not read back: %v", body, err)
	}
	out := map[string][]string{}
	for _, o := range opts {
		out[o.Section+"."+o.Name] = append(out[o.Section+"."+o.Name], o.Value)
	}
	return out
}

// TestADescriptionsSocketIsRenderedAsActivatedReadsIt: a description with a socket renders, on
// Linux, Name.service naming Name.socket in Sockets= beside the unit Name.socket, exactly so, whose
// ListenStream= is the path (its % doubled) or the address, whose FileDescriptorName= is Name (the
// name LISTEN_FDNAMES gives, which listen.Activated matches) and whose path's socket is 0600, wanted by
// sockets.target; and on macOS the plist's Sockets, exactly so, keyed Name (the name
// launch_activate_socket takes), SockType stream, with SockPathName and SockPathMode 384 (0600), or
// SockNodeName and SockServiceName. Each is read back by go-systemd's unit reader and by an XML
// reading of the plist, in the shape listen.Activated reads.
//
// What it costs when this fails: the program asks for its socket by its name and the system hands
// it none, or one on another path or port, or a socket anyone on the computer can connect to.
func TestADescriptionsSocketIsRenderedAsActivatedReadsIt(t *testing.T) {
	t.Parallel()
	service := "[Service]\nExecStart=/usr/bin/app\nSockets=app.socket\nRestart=no\n\n[Install]\nWantedBy=default.target\n"
	head := "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<plist version=\"1.0\"><dict>\n<key>Label</key><string>com.example.app</string>\n<key>ProgramArguments</key><array><string>/usr/bin/app</string></array>\n<key>RunAtLoad</key><true/>\n"
	rows := []struct {
		goos, socket, body string
		want               map[string]string // what the reader reads back, by key
	}{
		{"linux", "/run/app%1.sock", "[Socket]\nListenStream=/run/app%%1.sock\nFileDescriptorName=app\nSocketMode=0600\n\n[Install]\nWantedBy=sockets.target\n",
			map[string]string{"Socket.ListenStream": "/run/app%%1.sock", "Socket.FileDescriptorName": "app", "Socket.SocketMode": "0600", "Install.WantedBy": "sockets.target"}},
		{"linux", "127.0.0.1:8080", "[Socket]\nListenStream=127.0.0.1:8080\nFileDescriptorName=app\n\n[Install]\nWantedBy=sockets.target\n",
			map[string]string{"Socket.ListenStream": "127.0.0.1:8080", "Socket.FileDescriptorName": "app", "Install.WantedBy": "sockets.target"}},
		{"linux", "[::1]:8080", "[Socket]\nListenStream=[::1]:8080\nFileDescriptorName=app\n\n[Install]\nWantedBy=sockets.target\n",
			map[string]string{"Socket.ListenStream": "[::1]:8080", "Socket.FileDescriptorName": "app", "Install.WantedBy": "sockets.target"}},
		{"darwin", "/tmp/a&b.sock", head + "<key>Sockets</key><dict><key>com.example.app</key><dict><key>SockType</key><string>stream</string><key>SockPathName</key><string>/tmp/a&amp;b.sock</string><key>SockPathMode</key><integer>384</integer></dict></dict>\n</dict></plist>\n",
			map[string]string{"SockType": "stream", "SockPathName": "/tmp/a&b.sock", "SockPathMode": "384"}},
		{"darwin", "[::1]:8080", head + "<key>Sockets</key><dict><key>com.example.app</key><dict><key>SockType</key><string>stream</string><key>SockNodeName</key><string>::1</string><key>SockServiceName</key><string>8080</string></dict></dict>\n</dict></plist>\n",
			map[string]string{"SockType": "stream", "SockNodeName": "::1", "SockServiceName": "8080"}},
	}
	for _, r := range rows {
		dir := t.TempDir()
		name := map[string]string{"linux": "app", "darwin": "com.example.app"}[r.goos]
		p, err := render(hostOf(r.goos, dir), Description{Name: name, Argv: []string{"/usr/bin/app"}, Sockets: []string{r.socket}})
		if err != nil {
			t.Errorf("%s, the socket %s: %v", r.goos, r.socket, err)
			continue
		}
		got := map[string]string{}
		if r.goos == "linux" {
			want := []File{{Path: filepath.Join(dir, "app.service"), Body: service}, {Path: filepath.Join(dir, "app.socket"), Body: r.body}}
			if p.Name != "app.service" || !slices.Equal(p.Files, want) {
				t.Errorf("linux, the socket %s renders\n%+v\nwant app.service and the files\n%+v", r.socket, p, want)
				continue
			}
			if sockets := unitValues(t, service)["Service.Sockets"]; !slices.Equal(sockets, []string{"app.socket"}) {
				t.Errorf("linux: the service reads back Sockets= %q, want app.socket", sockets)
			}
			for key, values := range unitValues(t, r.body) {
				if len(values) != 1 {
					t.Errorf("linux, the socket %s: %s is set %d times", r.socket, key, len(values))
				}
				got[key] = values[0]
			}
		} else {
			if len(p.Files) != 1 || p.Files[0].Body != r.body {
				t.Errorf("darwin, the socket %s renders\n%+v\nwant the body\n%s", r.socket, p, r.body)
				continue
			}
			var root plistNode
			if err := xml.Unmarshal([]byte(r.body), &root); err != nil || len(root.Nodes) != 1 {
				t.Fatalf("darwin: the plist is not read back: %v", err)
			}
			entries := root.Nodes[0].dict()["Sockets"].dict()
			if len(entries) != 1 {
				t.Errorf("darwin, the socket %s: Sockets holds %d entries, want 1", r.socket, len(entries))
			}
			for key, v := range entries[name].dict() {
				got[key] = v.Text
			}
		}
		if !maps.Equal(got, r.want) {
			t.Errorf("%s, the socket %s reads back %q, want %q", r.goos, r.socket, got, r.want)
		}
	}
}

// TestASocketTheSystemCannotTakeIsRefusedNotDropped: on Linux and macOS two sockets, a host name, an
// address with no port, a port of 0, an address with a zone, a relative path, a path not in its clean
// form and a path one byte longer than the socket address holds (107 on Linux, 103 on macOS) are
// refused with ErrUsage, while one of that length renders; on Linux so is a path with a control
// character or a backslash or that ends in whitespace; on Windows a socket of either kind is refused
// with ErrUsage, never dropped; and a Linux plan whose .socket file has a name the package does not
// take is refused before anything is run.
//
// What it costs when this fails: a second socket is dropped without a word, the system listens on
// another address or path than the description named, or a socket unit's name reaches systemctl as
// an option.
func TestASocketTheSystemCannotTakeIsRefusedNotDropped(t *testing.T) {
	t.Parallel()
	ok := map[string][]string{"linux": {"/usr/bin/app"}, "darwin": {"/usr/bin/app"}, "windows": {`C:\app.exe`}}
	most := map[string]int{"linux": 107, "darwin": 103}
	for _, goos := range []string{"linux", "darwin", "windows"} {
		h := hostOf(goos, t.TempDir())
		app := func(sockets ...string) Description {
			return Description{Name: "app", Argv: ok[goos], Sockets: sockets}
		}
		refused := map[string]Description{"two sockets": app("/run/a.sock", "/run/b.sock")}
		if goos == "windows" {
			refused["a path"] = app("/run/app.sock")
			refused["an address"] = app("127.0.0.1:8080")
		} else {
			refused["a host name"] = app("localhost:8080")
			refused["no port"] = app("127.0.0.1")
			refused["the port 0"] = app("127.0.0.1:0")
			refused["a zone"] = app("[fe80::1%eth0]:8080")
			refused["a relative path"] = app("run/app.sock")
			refused["a path not clean"] = app("/run/../app.sock")
			refused["a path one byte too long"] = app("/" + strings.Repeat("a", most[goos]))
			if _, err := render(h, app("/"+strings.Repeat("a", most[goos]-1))); err != nil {
				t.Errorf("%s, a path of %d bytes: %v", goos, most[goos], err)
			}
		}
		if goos == "linux" {
			refused["a path with a newline"] = app("/run/a\nb.sock")
			refused["a path with a backslash"] = app(`/run/a\b.sock`)
			refused["a path that ends in a space"] = app("/run/app.sock ")
		}
		for what, d := range refused {
			if p, err := render(h, d); !errors.Is(err, ErrUsage) {
				t.Errorf("%s, %s: %+v, %v; want ErrUsage", goos, what, p, err)
			}
		}
		if len(refused) != map[string]int{"linux": 11, "darwin": 8, "windows": 3}[goos] {
			t.Fatalf("%s: %d refusals", goos, len(refused))
		}
	}
	for _, name := range []string{"-app.socket", "App.socket"} {
		dir := t.TempDir()
		p := Plan{Name: "app.service", Files: []File{
			{Path: filepath.Join(dir, "app.service"), Body: "[Service]\nExecStart=/usr/bin/app\n"},
			{Path: filepath.Join(dir, name), Body: "[Socket]\nListenStream=/run/app.sock\n"},
		}}
		fake := &system{goos: "linux"}
		if err := install(t.Context(), hostOf("linux", dir), p, fake.run); !errors.Is(err, ErrUsage) || len(fake.ran) != 0 {
			t.Errorf("a plan with the socket unit %s: %v and ran %q, want ErrUsage and nothing run", name, err, fake.ran)
		}
	}
}

// TestALinuxSocketUnitIsInstalledQueriedAndRemovedWithItsService: on the fake systemd, a rendered
// plan with a socket is installed by one enable --now of the service and its socket unit, then each
// asked for; queried by asking each; stopped and started by one systemctl stop and one start of the
// socket unit with the service; removed by dropping the socket unit before the service, then
// asking each; and both files are written and then removed. A socket unit systemd holds but has not
// enabled fails the install, naming it, and makes Query answer not Enabled; one it still holds after
// a removal fails it; and when systemctl disable fails, the enable links of both units are removed by
// the package.
//
// What it costs when this fails: a service is installed with no socket listening for it, a removed
// one's socket still starts its program on a connection, a stopped one's socket starts it again on
// the next connection, or one started again has no socket listening, or Query says a socket service
// is installed when its socket is not.
func TestALinuxSocketUnitIsInstalledQueriedAndRemovedWithItsService(t *testing.T) {
	t.Parallel()
	ctl := func(args ...string) []string { return append([]string{"systemctl", "--user"}, args...) }
	show := func(u string) []string { return ctl("show", "-p", "LoadState,UnitFileState,ActiveState", u) }
	plan := func(dir string) (Plan, *system) {
		p, err := render(hostOf("linux", dir), Description{Name: "app", Argv: []string{"/usr/bin/app"}, Sockets: []string{"/run/app.sock"}})
		if err != nil || len(p.Files) != 2 {
			t.Fatalf("the plan: %+v, %v", p, err)
		}
		return p, &system{goos: "linux", files: []string{p.Files[0].Path, p.Files[1].Path}}
	}
	there := func(path string) bool { _, err := os.Lstat(path); return err == nil }

	dir := t.TempDir()
	p, sys := plan(dir)
	h := hostOf("linux", dir)
	steps := []struct {
		step string
		do   func() error
		want [][]string
	}{
		{"install", func() error { return install(t.Context(), h, p, sys.run) },
			[][]string{ctl("daemon-reload"), ctl("enable", "--now", "app.service", "app.socket"), show("app.service"), show("app.socket")}},
		{"query", func() error {
			st, err := query(t.Context(), h, p, sys.run)
			if err == nil && (!st.Installed || !st.Enabled || !st.Active) {
				return errors.New("not installed, enabled and active")
			}
			return err
		}, [][]string{show("app.service"), show("app.socket")}},
		{"stop", func() error { return stop(t.Context(), h, p, sys.run) }, [][]string{ctl("stop", "app.socket", "app.service")}},
		{"start", func() error { return start(t.Context(), h, p, sys.run) }, [][]string{ctl("start", "app.socket", "app.service")}},
		{"remove", func() error { return remove(t.Context(), h, p, sys.run) },
			[][]string{show("app.socket"), ctl("stop", "app.socket"), ctl("disable", "app.socket"), show("app.service"), ctl("disable", "app.service"), ctl("daemon-reload"), show("app.service"), show("app.socket")}},
	}
	for _, s := range steps {
		sys.ran = nil
		if err := s.do(); err != nil {
			t.Errorf("%s: %v", s.step, err)
		}
		if !slices.EqualFunc(sys.ran, s.want, slices.Equal) {
			t.Errorf("%s ran\n%q\nwant\n%q", s.step, sys.ran, s.want)
		}
		for _, f := range p.Files {
			if there(f.Path) != (s.step != "remove") {
				t.Errorf("after the %s, %s is there: %t", s.step, f.Path, there(f.Path))
			}
		}
	}

	held := t.TempDir()
	hp, hsys := plan(held)
	socket := func(state string) Runner {
		return func(ctx context.Context, argv []string) ([]byte, int, error) {
			if argv[2] == "show" && argv[len(argv)-1] == "app.socket" {
				return []byte(state), 0, nil
			}
			return hsys.run(ctx, argv)
		}
	}
	disabled := socket("LoadState=loaded\nUnitFileState=disabled\nActiveState=active\n")
	if err := install(t.Context(), hostOf("linux", held), hp, disabled); err == nil || !strings.Contains(err.Error(), "its socket unit app.socket is installed: true, enabled: false") {
		t.Errorf("an install whose socket unit is not enabled: %v, want an error naming it", err)
	}
	if st, err := query(t.Context(), hostOf("linux", held), hp, disabled); err != nil || !st.Installed || st.Enabled {
		t.Errorf("a query whose socket unit is not enabled: %+v, %v; want installed and not enabled", st, err)
	}
	if err := remove(t.Context(), hostOf("linux", held), hp, socket("LoadState=loaded\nUnitFileState=enabled\nActiveState=active\n")); err == nil || !strings.Contains(err.Error(), "still holds it") {
		t.Errorf("a removal whose socket unit is still held: %v, want an error", err)
	}

	link, linux := enableLinks(t)
	failed := t.TempDir()
	fp, fsys := plan(failed)
	if err := install(t.Context(), linux(failed), fp, fsys.run); err != nil {
		t.Fatal(err)
	}
	links := []string{
		link(fp.Files[0].Path, filepath.Join(failed, "default.target.wants", "app.service")),
		link(fp.Files[1].Path, filepath.Join(failed, "sockets.target.wants", "app.socket")),
	}
	fsys.fail = map[string]int{"disable": 1}
	if err := remove(t.Context(), linux(failed), fp, fsys.run); err == nil || !strings.Contains(err.Error(), "removed the enable links") {
		t.Errorf("a removal whose disables exit 1: %v, want the exit and the links the package removed", err)
	}
	for _, l := range links {
		if there(l) {
			t.Errorf("the enable link %s is left after a disable that failed", l)
		}
	}
}

// TestALinuxRemovalWhoseStopFailedReturnsItThoughTheDisableRan: a removal of an active unit whose
// systemctl stop exits 1 and whose disable succeeds returns the stop's exit.
//
// What it costs when this fails: Remove reports a unit gone whose program still runs, as systemd
// answers not-found for a running unit once its file is removed.
func TestALinuxRemovalWhoseStopFailedReturnsItThoughTheDisableRan(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := plans(dir)["linux"]
	sys := &system{goos: "linux", files: []string{p.Files[0].Path, p.Files[1].Path}}
	if err := install(t.Context(), hostOf("linux", dir), p, sys.run); err != nil {
		t.Fatal(err)
	}
	sys.fail = map[string]int{"stop": 1}
	err := remove(t.Context(), hostOf("linux", dir), p, sys.run)
	if err == nil || !strings.Contains(err.Error(), "stop app.timer exited 1") {
		t.Errorf("a removal whose stop exits 1 and disable runs: %v, want the stop's exit", err)
	}
	disable := []string{"systemctl", "--user", "disable", "app.timer"}
	if !slices.ContainsFunc(sys.ran, func(argv []string) bool { return slices.Equal(argv, disable) }) {
		t.Errorf("the removal ran %q, with no disable", sys.ran)
	}
}

// socketUnitFake is the fake systemd's answer for one socket unit beside the system fake's for the
// service: systemd loads it when its file is there at a reload, an enable --now that names it
// enables and starts it, and a stop or a disable of it acts on it alone. stopFails makes its stop
// exit 1 and do nothing.
type socketUnitFake struct {
	sys                   *system
	unit, path            string
	load, enabled, active bool
	stopFails             bool
	ran                   [][]string
}

func (f *socketUnitFake) run(ctx context.Context, argv []string) ([]byte, int, error) {
	f.ran = append(f.ran, slices.Clone(argv))
	verb := argv[2]
	switch {
	case verb == "daemon-reload":
		_, err := os.Lstat(f.path)
		f.load = err == nil
	case verb == "enable" && slices.Contains(argv, f.unit):
		f.enabled, f.active = true, f.active || slices.Contains(argv, "--now")
	case verb == "stop" && slices.Contains(argv[3:len(argv)-1], f.unit): // with the service after it
		f.active = false
	case verb == "disable" && f.load && argv[3] != f.unit && slices.Contains(argv, f.unit): // with the service before it
		f.enabled = false
	case argv[len(argv)-1] != f.unit:
	case verb == "stop" && f.stopFails:
		return []byte("refused"), 1, nil
	case verb == "stop":
		f.active = false
		return nil, 0, nil
	case verb == "disable" && !f.load:
		return []byte("Failed to disable unit: Unit file " + f.unit + " does not exist."), 1, nil
	case verb == "disable":
		f.enabled = false
		return nil, 0, nil
	case verb == "show":
		load, file, active := "not-found", "", "inactive"
		if f.load {
			load, file = "loaded", "disabled"
		}
		if f.enabled {
			file = "enabled"
		}
		if f.active {
			active = "active"
		}
		return []byte("LoadState=" + load + "\nUnitFileState=" + file + "\nActiveState=" + active + "\n"), 0, nil
	}
	return f.sys.run(ctx, argv)
}

// TestASocketUnitThePlanNoLongerNamesIsDroppedByInstallAndRemove: on the fake systemd, a service
// installed with a socket and then installed again, or removed, with a plan of the same Description
// that names no socket has its socket unit app.socket stopped and disabled before the reload, and the
// file removed; Install and Remove succeed, and an Install again runs nothing that names it. Another
// socket unit in the folder is left as it is, and a socket unit whose stop fails fails the Install
// and keeps its file.
//
// What it costs when this fails: a Description changed to name no socket leaves the old socket
// listening, enabled, and starting the new program on a connection whatever its restart says, on an
// address the caller has just taken out; after a Remove it stays enabled for the next service of the
// name.
func TestASocketUnitThePlanNoLongerNamesIsDroppedByInstallAndRemove(t *testing.T) {
	t.Parallel()
	ctl := func(args ...string) []string { return append([]string{"systemctl", "--user"}, args...) }
	app := Description{Name: "app", Argv: []string{"/usr/bin/app"}}
	plans := func(dir string) (with, without Plan) {
		sock := app
		sock.Sockets = []string{"/run/app.sock"}
		with, err := render(hostOf("linux", dir), sock)
		if err != nil || len(with.Files) != 2 {
			t.Fatalf("the plan with a socket: %+v, %v", with, err)
		}
		without, err = render(hostOf("linux", dir), app)
		if err != nil || len(without.Files) != 1 {
			t.Fatalf("the plan with none: %+v, %v", without, err)
		}
		return with, without
	}
	installed := func(dir string) (Plan, Plan, *socketUnitFake) {
		with, without := plans(dir)
		f := &socketUnitFake{sys: &system{goos: "linux", files: []string{with.Files[0].Path, with.Files[1].Path}}, unit: "app.socket", path: with.Files[1].Path}
		if err := install(t.Context(), hostOf("linux", dir), with, f.run); err != nil {
			t.Fatalf("the install with a socket: %v", err)
		}
		if !f.enabled || !f.active {
			t.Fatalf("the install with a socket left app.socket enabled: %t, active: %t", f.enabled, f.active)
		}
		f.sys.files = []string{without.Files[0].Path}
		f.ran = nil
		return with, without, f
	}
	dropped := func(step string, f *socketUnitFake) {
		t.Helper()
		if _, err := os.Lstat(f.path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("after the %s with no socket, %s is there: %v", step, f.path, err)
		}
		if f.load || f.enabled || f.active {
			t.Errorf("after the %s with no socket, app.socket is loaded: %t, enabled: %t, active: %t", step, f.load, f.enabled, f.active)
		}
		stop, disable, reload := slices.IndexFunc(f.ran, eq(ctl("stop", "app.socket"))), slices.IndexFunc(f.ran, eq(ctl("disable", "app.socket"))), slices.IndexFunc(f.ran, eq(ctl("daemon-reload")))
		if stop < 0 || disable < stop || reload < disable {
			t.Errorf("the %s with no socket ran\n%q\nwant a stop and a disable of app.socket, then a reload", step, f.ran)
		}
	}

	dir := t.TempDir()
	other := filepath.Join(dir, "other.socket")
	if err := os.WriteFile(other, []byte("[Socket]\nListenStream=/run/other.sock\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, without, f := installed(dir)
	if err := install(t.Context(), hostOf("linux", dir), without, f.run); err != nil {
		t.Errorf("the install again with no socket: %v", err)
	}
	dropped("install", f)
	if _, err := os.Lstat(other); err != nil {
		t.Errorf("the install with no socket touched %s: %v", other, err)
	}
	f.ran = nil
	if err := install(t.Context(), hostOf("linux", dir), without, f.run); err != nil {
		t.Errorf("a third install with no socket: %v", err)
	}
	if slices.ContainsFunc(f.ran, func(argv []string) bool { return slices.Contains(argv, "app.socket") }) {
		t.Errorf("a third install with no socket ran %q, naming app.socket, which is gone", f.ran)
	}

	removed := t.TempDir()
	_, without, f = installed(removed)
	if err := remove(t.Context(), hostOf("linux", removed), without, f.run); err != nil {
		t.Errorf("the removal with no socket: %v", err)
	}
	dropped("removal", f)

	kept := t.TempDir()
	_, without, f = installed(kept)
	f.stopFails = true
	if err := install(t.Context(), hostOf("linux", kept), without, f.run); err == nil || !strings.Contains(err.Error(), "app.socket") {
		t.Errorf("an install with no socket whose stop of app.socket fails: %v, want an error naming it", err)
	}
	if _, err := os.Lstat(f.path); err != nil {
		t.Errorf("a socket unit whose stop failed lost its file, so an Install again cannot find it: %v", err)
	}
}

// eq is a test that argv is want.
func eq(want []string) func([]string) bool {
	return func(argv []string) bool { return slices.Equal(argv, want) }
}
