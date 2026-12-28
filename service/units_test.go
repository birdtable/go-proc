package service

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// noRun is a Runner that fails the test, as the call it is given to runs no program.
func noRun(t *testing.T) Runner {
	t.Helper()
	return func(_ context.Context, argv []string) ([]byte, int, error) {
		t.Errorf("%q was run, and the call runs no program", argv)
		return nil, 1, nil
	}
}

// put writes each file of p that has a path, as Install writes it.
func put(t *testing.T, p Plan) {
	t.Helper()
	for _, f := range p.Files {
		if f.Path == "" {
			continue
		}
		if err := os.WriteFile(f.Path, f.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// storedArgv is a program each system's Description takes.
func storedArgv(goos string) []string {
	if goos == "windows" {
		return []string{`C:\app.exe`, "--to", "a b"}
	}
	return []string{"/usr/bin/app", "--to", "a b"}
}

// TestStoredIsThePlanADescriptionWrote: with the files of a rendered Description on disk, in each
// scope, Stored of its Name is that plan whole: on Linux the service, with its socket unit second when
// it has one, and on macOS the plist; Program reads the Description's program from it. On Windows it is
// the task's name with one file of no path and no body.
//
// What it costs when this fails: a program that kept no Description stops, reads or removes another
// unit than the one it named, or stops a service whose socket unit it never saw, which the next
// connection starts again.
func TestStoredIsThePlanADescriptionWrote(t *testing.T) {
	t.Parallel()
	for _, r := range []struct {
		goos    string
		sockets []string
		files   int
	}{
		{"linux", nil, 1}, {"linux", []string{"127.0.0.1:8080"}, 2}, {"darwin", nil, 1}, {"windows", nil, 1},
	} {
		for _, s := range []Scope{User, System} {
			h := systemHost(r.goos, t.TempDir(), t.TempDir(), true)
			d := Description{Name: "com.example.app", Scope: s, Argv: storedArgv(r.goos), Sockets: r.sockets}
			want, err := render(h, d)
			if err != nil {
				t.Fatalf("%s, scope %d: the plan: %v", r.goos, s, err)
			}
			put(t, want)
			if r.goos == "windows" {
				want.Files = []File{{UTF16: true}}
			}
			got, err := stored(h, d.Name, s)
			if err != nil || len(got.Files) != r.files || !reflect.DeepEqual(got, want) {
				t.Errorf("%s, scope %d, sockets %q: Stored is\n%+v, %v\nwant\n%+v", r.goos, s, r.sockets, got, err, want)
				continue
			}
			argv, err := program(h, got)
			if r.goos == "windows" {
				if !errors.Is(err, errors.ErrUnsupported) {
					t.Errorf("windows: Program of the stored plan gave %q, %v; want ErrUnsupported", argv, err)
				}
			} else if err != nil || !slices.Equal(argv, d.Argv) {
				t.Errorf("%s: Program of the stored plan is %q, %v; want %q", r.goos, argv, err, d.Argv)
			}
		}
	}
}

// TestAStoredSocketIsStoppedWithItsService: on Linux, Stop of a stored plan whose folder holds the
// service's socket unit stops both units, and a socket unit left with no service is still the second
// file of the plan, after the service's with no body.
//
// What it costs when this fails: a stopped service is started again by the next connection to the
// socket systemd still listens on.
func TestAStoredSocketIsStoppedWithItsService(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := hostOf("linux", dir)
	service, socket := filepath.Join(dir, "app.service"), filepath.Join(dir, "app.socket")
	put(t, Plan{Files: []File{{Path: service, Body: "[Service]\nExecStart=/usr/bin/app\n"}, {Path: socket, Body: "[Socket]\nListenStream=127.0.0.1:8080\n"}}})
	p, err := stored(h, "app", User)
	if err != nil {
		t.Fatal(err)
	}
	sys := &system{goos: "linux", files: []string{service}, load: "loaded", active: true, enabled: true}
	if err := stop(t.Context(), h, p, sys.run); err != nil {
		t.Errorf("Stop of the stored plan: %v", err)
	}
	if !slices.ContainsFunc(sys.ran, func(argv []string) bool {
		return slices.Contains(argv, "stop") && slices.Contains(argv, "app.service") && slices.Contains(argv, "app.socket")
	}) {
		t.Errorf("Stop of the stored plan ran %q, want one stop of app.service and app.socket", sys.ran)
	}
	if err := os.Remove(service); err != nil {
		t.Fatal(err)
	}
	p, err = stored(h, "app", User)
	if err != nil || len(p.Files) != 2 || p.Files[0] != (File{Path: service}) || p.Files[1].Path != socket || p.Files[1].Body == "" {
		t.Errorf("with the socket unit alone on disk Stored is %+v, %v; want the service with no body, then the socket unit", p, err)
	}
}

// loneSystemd is a systemctl that keeps each unit apart, as systemd does: loaded by its file in dir, or
// by held for one whose file is gone, and active by name. A stop of several units stops each one that is
// loaded or active, and exits 5 when one was neither.
type loneSystemd struct {
	dir    string
	held   []string
	active map[string]bool
	named  []string // each unit a call but show named
}

func (s *loneSystemd) run(_ context.Context, argv []string) ([]byte, int, error) {
	args := argv[2:] // systemctl --user
	loaded := func(unit string) bool {
		_, err := os.Lstat(filepath.Join(s.dir, unit))
		return err == nil || slices.Contains(s.held, unit)
	}
	if args[0] == "show" {
		load, active, unit := "not-found", "inactive", args[len(args)-1]
		if loaded(unit) {
			load = "loaded"
		}
		if s.active[unit] {
			active = "active"
		}
		return []byte("LoadState=" + load + "\nUnitFileState=\nActiveState=" + active + "\n"), 0, nil
	}
	s.named = append(s.named, args[1:]...)
	code := 0
	for _, unit := range args[1:] {
		switch known := loaded(unit); {
		case args[0] == "stop" && !known && !s.active[unit]:
			code = 5
		case args[0] == "stop":
			s.active[unit] = false
		case !known:
			code = 1
		}
	}
	return []byte(args[0]), code, nil
}

// TestASocketUnitAloneIsListedStoppedAndRemovedByItsName: on Linux, with a socket unit that listens and
// has no service file, beside another service with its socket, Units lists its name. Stored of it reads
// not installed, Install and Enable refuse it with ErrUsage and Program matches fs.ErrNotExist. Stop
// ends the socket with no error, and Remove removes its file, after which Units lists it no more; no
// call names another unit, and the other two units run on. Where systemd still holds the service whose
// file is gone, Stop ends both.
//
// What it costs when this fails: a program that removes what Units lists leaves its socket listening,
// takes a stop that worked for one that failed, or ends a unit it did not name.
func TestASocketUnitAloneIsListedStoppedAndRemovedByItsName(t *testing.T) {
	t.Parallel()
	for _, held := range [][]string{nil, {"app.service"}} {
		dir := t.TempDir()
		h := hostOf("linux", dir)
		const socket = "[Socket]\nListenStream=127.0.0.1:8080\n"
		put(t, Plan{Files: []File{
			{Path: filepath.Join(dir, "app.socket"), Body: socket},
			{Path: filepath.Join(dir, "app-b.socket"), Body: socket},
			{Path: filepath.Join(dir, "app-b.service"), Body: "[Service]\nExecStart=/usr/bin/app\n"},
		}})
		sys := &loneSystemd{dir: dir, held: held, active: map[string]bool{"app.socket": true, "app-b.socket": true, "app-b.service": true}}
		for _, unit := range held {
			sys.active[unit] = true
		}
		listed := func(step string, want ...string) {
			t.Helper()
			if got, err := units(t.Context(), h, "app", User, noRun(t)); err != nil || !slices.Equal(got, want) {
				t.Errorf("held %q, %s: Units is %q, %v; want %q", held, step, got, err, want)
			}
		}
		listed("before Remove", "app", "app-b")
		p, err := stored(h, "app", User)
		if err != nil {
			t.Fatal(err)
		}
		if st, err := query(t.Context(), h, p, sys.run); err != nil || st.Installed != (held != nil) {
			t.Errorf("held %q: Query reads %+v, %v; want installed %t", held, st, err, held != nil)
		}
		if err := install(t.Context(), h, p, noRun(t)); !errors.Is(err, ErrUsage) {
			t.Errorf("held %q: Install gave %v, want ErrUsage", held, err)
		}
		if err := enable(t.Context(), h, p, noRun(t)); !errors.Is(err, ErrUsage) {
			t.Errorf("held %q: Enable gave %v, want ErrUsage", held, err)
		}
		if argv, err := program(h, p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("held %q: Program is %q, %v; want fs.ErrNotExist", held, argv, err)
		}
		if err := stop(t.Context(), h, p, sys.run); err != nil || sys.active["app.socket"] || sys.active["app.service"] {
			t.Errorf("held %q: Stop gave %v and left %v active; want app.socket and app.service ended", held, err, sys.active)
		}
		sys.held = nil
		if err := remove(t.Context(), h, p, sys.run); err != nil {
			t.Errorf("held %q: Remove gave %v", held, err)
		}
		listed("after Remove", "app-b")
		if !sys.active["app-b.socket"] || !sys.active["app-b.service"] || slices.ContainsFunc(sys.named, func(u string) bool { return u != "app.socket" && u != "app.service" }) {
			t.Errorf("held %q: the calls named %q and left %v active; want app's units alone named, and app-b's active", held, sys.named, sys.active)
		}
	}
}

// TestAMaskedSocketUnitAloneIsNotListed: on Linux Units leaves out a socket unit that is a mask, a link
// to /dev/null, and has no service file. It lists one with text in it, one Stored gives an error of,
// and a service whose socket unit is a mask.
//
// What it costs when this fails: a program that removes what Units lists deletes the link a person made
// to keep a socket shut, and the socket can be started again.
func TestAMaskedSocketUnitAloneIsNotListed(t *testing.T) {
	t.Parallel()
	const service, socket = "[Service]\nExecStart=/usr/bin/app\n", "[Socket]\nListenStream=127.0.0.1:8080\n"
	for _, r := range []struct {
		service, socket string // the text of each file: with none, no service file, and a mask of the socket
		want            []string
	}{
		{"", "", nil},
		{"", socket, []string{"app"}},
		{"", socket + "\x00", []string{"app"}},
		{service, "", []string{"app"}},
	} {
		dir := t.TempDir()
		h, at := hostOf("linux", dir), filepath.Join(dir, "app.socket")
		if r.service != "" {
			put(t, Plan{Files: []File{{Path: filepath.Join(dir, "app.service"), Body: r.service}}})
		}
		if r.socket == "" && here().goos != "windows" {
			if err := os.Symlink("/dev/null", at); err != nil {
				t.Fatal(err)
			}
		} else { // Windows has no /dev/null: an empty file is the same reading
			put(t, Plan{Files: []File{{Path: at, Body: r.socket}}})
		}
		if got, err := units(t.Context(), h, "app", User, noRun(t)); err != nil || !slices.Equal(got, r.want) {
			t.Errorf("the service %q and the socket unit %q: Units is %q, %v; want %q", r.service, r.socket, got, err, r.want)
		}
	}
}

// TestStopOfASocketUnitAloneNamesItsServiceUnlessSystemdHasNone: on Linux, Stop of Stored's plan of a
// socket unit with no service file asks systemd for the service first. It stops the socket unit alone
// where the service is not found and inactive or failed, and both where it is not found and active or
// deactivating, masked, or loaded from another folder. Where the question fails Stop is an error, and
// nothing is stopped.
//
// What it costs when this fails: a service whose file is gone runs on after a Stop that gave no error.
func TestStopOfASocketUnitAloneNamesItsServiceUnlessSystemdHasNone(t *testing.T) {
	t.Parallel()
	alone, both := []string{"app.socket"}, []string{"app.service", "app.socket"}
	for _, r := range []struct {
		load, active string
		code         int // the question's exit
		want         []string
	}{
		{"not-found", "inactive", 0, alone},
		{"not-found", "failed", 0, alone},
		{"not-found", "active", 0, both},
		{"not-found", "deactivating", 0, both},
		{"masked", "inactive", 0, both},
		{"loaded", "inactive", 0, both},
		{"not-found", "inactive", 1, nil},
	} {
		dir := t.TempDir()
		h := hostOf("linux", dir)
		put(t, Plan{Files: []File{{Path: filepath.Join(dir, "app.socket"), Body: "[Socket]\nListenStream=127.0.0.1:8080\n"}}})
		p, err := stored(h, "app", User)
		if err != nil {
			t.Fatal(err)
		}
		var stopped []string
		err = stop(t.Context(), h, p, func(_ context.Context, argv []string) ([]byte, int, error) {
			if argv[2] == "show" {
				return []byte("LoadState=" + r.load + "\nUnitFileState=\nActiveState=" + r.active + "\n"), r.code, nil
			}
			stopped = append(stopped, argv[3:]...)
			return nil, 0, nil
		})
		slices.Sort(stopped)
		if (err != nil) != (r.code != 0) || !slices.Equal(stopped, r.want) {
			t.Errorf("%s and %s, the question's exit %d: Stop gave %v and stopped %q, want %q", r.load, r.active, r.code, err, stopped, r.want)
		}
	}
}

// TestAStoredUnitFileSystemdWouldMisreadIsAnError: on Linux, Stored of a unit whose service file or
// socket unit's holds a NUL, or a carriage return with no newline after it, is an error that names the
// file, what it holds and at which byte, and matches neither ErrUsage nor fs.ErrNotExist; and Units
// lists the unit by its name. A carriage return that ends a line with its newline is no error.
//
// What it costs when this fails: Stored gives a plan that Query, Stop and Remove each refuse as the
// caller's own mistake.
func TestAStoredUnitFileSystemdWouldMisreadIsAnError(t *testing.T) {
	t.Parallel()
	const service, socket = "[Service]\nExecStart=/usr/bin/app\n", "[Socket]\nListenStream=127.0.0.1:8080\n"
	for _, r := range []struct{ service, socket, file, says string }{
		{service + "\x00", socket, "app.service", "a NUL at byte 33"},
		{service + "\rUser=root\n", socket, "app.service", "a carriage return at byte 33"},
		{service, socket + "\x00", "app.socket", "a NUL at byte 37"},
		{service, socket + "\r", "app.socket", "a carriage return at byte 37"},
		{"[Service]\r\nExecStart=/usr/bin/app\r\n", socket, "", ""},
	} {
		dir := t.TempDir()
		h := hostOf("linux", dir)
		put(t, Plan{Files: []File{{Path: filepath.Join(dir, "app.service"), Body: r.service}, {Path: filepath.Join(dir, "app.socket"), Body: r.socket}}})
		if got, err := units(t.Context(), h, "app", User, noRun(t)); err != nil || !slices.Equal(got, []string{"app"}) {
			t.Errorf("%q and %q: Units is %q, %v; want app", r.service, r.socket, got, err)
		}
		p, err := stored(h, "app", User)
		if r.says == "" {
			if err != nil || len(p.Files) != 2 {
				t.Errorf("%q: Stored is %+v, %v; want the plan", r.service, p, err)
			}
			continue
		}
		if err == nil || errors.Is(err, ErrUsage) || errors.Is(err, fs.ErrNotExist) || len(p.Files) != 0 {
			t.Errorf("%q and %q: Stored is %+v, %v; want no plan and an error of the file", r.service, r.socket, p, err)
			continue
		}
		if !strings.Contains(err.Error(), filepath.Join(dir, r.file)+" holds "+r.says) {
			t.Errorf("the error says %q, want %s and %q", err, r.file, r.says)
		}
	}
}

// TestAStoredPlanWithNoFileIsQueriedStoppedAndRemovedAndNeverInstalled: with no file on disk, for a
// unit the system's tool still holds, Stored gives a plan with one empty Body. Install and Enable of
// it, and on Windows Disable, are refused with ErrUsage, with nothing run and nothing written; Query
// reads it installed, Stop ends it and Remove drops it.
//
// What it costs when this fails: a label launchd holds after Disable can be named by no plan and runs
// until the user logs out, or an Install of a unit that is not there gives the system one with no
// program.
func TestAStoredPlanWithNoFileIsQueriedStoppedAndRemovedAndNeverInstalled(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"linux", "darwin", "windows"} {
		dir := t.TempDir()
		h := systemHost(goos, dir, dir, true)
		p, err := stored(h, "app", User)
		if err != nil || len(p.Files) != 1 || p.Files[0].Body != "" {
			t.Errorf("%s: Stored with no file is %+v, %v; want one file with no body", goos, p, err)
			continue
		}
		refused := map[string]error{
			"Install": install(t.Context(), h, p, noRun(t)),
			"Enable":  enable(t.Context(), h, p, noRun(t)),
		}
		if goos == "windows" {
			refused["Disable"] = disable(t.Context(), h, p, noRun(t))
		}
		for call, err := range refused {
			if !errors.Is(err, ErrUsage) || errors.Is(err, ErrNoLogin) {
				t.Errorf("%s: %s of a plan with no body gave %v, want ErrUsage and not ErrNoLogin", goos, call, err)
			}
		}
		if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
			t.Errorf("%s: the refused calls left %v (%v) in the folder, want nothing", goos, left, err)
		}
		sys := &system{goos: goos, enabled: true, active: true, pid: 7}
		switch goos {
		case "linux":
			sys.files, sys.load = []string{p.Files[0].Path}, "loaded"
		case "darwin":
			sys.labels = []string{"app"}
		default:
			task, err := render(h, Description{Name: "app", Argv: storedArgv(goos)})
			if err != nil {
				t.Fatal(err)
			}
			sys.held, sys.task = true, task.Files[0].Bytes()
		}
		if st, err := query(t.Context(), h, p, sys.run); err != nil || !st.Installed || st.Enabled != (goos != "darwin") {
			t.Errorf("%s: Query of a held unit with no file reads %+v, %v; want installed, and enabled but on macOS", goos, st, err)
		}
		if err := stop(t.Context(), h, p, sys.run); err != nil || sys.pid != 0 {
			t.Errorf("%s: Stop of a held unit with no file gave %v and left the pid %d", goos, err, sys.pid)
		}
		if err := remove(t.Context(), h, p, sys.run); err != nil {
			t.Errorf("%s: Remove of a unit with no file: %v", goos, err)
		}
		if st, err := query(t.Context(), h, p, sys.run); err != nil || st.Installed {
			t.Errorf("%s: after Remove, Query reads %+v, %v; want not installed", goos, st, err)
		}
	}
}

// TestAStoredFileThatCannotBeReadIsAnErrorAndNeverNoFile: on Linux a service's file or its socket
// unit's that is there and can't be read, and on macOS such a plist, are each an error that matches
// neither ErrUsage nor fs.ErrNotExist. So is a plist with no Label, and one whose Label is another
// name the package takes, by an error that says that Label and the file.
//
// What it costs when this fails: a unit that is installed reads as one that is not, so its caller
// installs over it, or stops a service and leaves its socket listening.
func TestAStoredFileThatCannotBeReadIsAnErrorAndNeverNoFile(t *testing.T) {
	t.Parallel()
	for _, r := range []struct{ goos, folder, file, body string }{
		{"linux", "app.service", "", ""},
		{"linux", "app.socket", "app.service", "[Service]\nExecStart=/usr/bin/app\n"},
		{"darwin", "app.plist", "", ""},
		{"darwin", "", "app.plist", "<plist version=\"1.0\"><dict></dict></plist>\n"},
		{"darwin", "", "app.plist", plist("com.example.other")},
	} {
		dir := t.TempDir()
		if r.folder != "" { // a folder at the file's path is there and no read of it gives a file
			if err := os.Mkdir(filepath.Join(dir, r.folder), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if r.file != "" {
			put(t, Plan{Files: []File{{Path: filepath.Join(dir, r.file), Body: r.body}}})
		}
		p, err := stored(hostOf(r.goos, dir), "app", User)
		if err == nil || errors.Is(err, ErrUsage) || errors.Is(err, fs.ErrNotExist) || len(p.Files) != 0 {
			t.Errorf("%s, with the folder %q and the file %q: Stored is %+v, %v; want no plan and an error of the file", r.goos, r.folder, r.file, p, err)
			continue
		}
		if strings.Contains(r.body, "com.example.other") && (!strings.Contains(err.Error(), `"com.example.other"`) || !strings.Contains(err.Error(), "app.plist")) {
			t.Errorf("the error of a plist whose Label is another says %q, want that Label and the file", err)
		}
	}
}

// TestStoredAndUnitsRefuseBeforeAnythingIsRead: on each system, Stored refuses a name the package does
// not take, Units an empty prefix and a nil Runner, and both a scope that is neither, and on Windows
// System for a caller not elevated, with ErrUsage and nothing run. On another system both are
// ErrAbsent.
//
// What it costs when this fails: a program that builds its prefix from an empty setting is given every
// program's units, and removes them; or a name with a path in it reads a file outside the folder.
func TestStoredAndUnitsRefuseBeforeAnythingIsRead(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"linux", "darwin", "windows"} {
		dir := t.TempDir()
		h := systemHost(goos, dir, dir, true)
		for _, name := range []string{"", "App", "app@1", "app.", "-app", ".app", "../app", `a\app`, "con"} {
			if p, err := stored(h, name, User); !errors.Is(err, ErrUsage) || len(p.Files) != 0 {
				t.Errorf("%s: Stored(%q) is %+v, %v; want ErrUsage", goos, name, p, err)
			}
		}
		_, serr := stored(h, "app", Scope(7))
		_, uerr := units(t.Context(), h, "app", Scope(7), noRun(t))
		_, empty := units(t.Context(), h, "", User, noRun(t))
		_, none := units(t.Context(), h, "app", User, nil)
		for what, err := range map[string]error{"Stored of scope 7": serr, "Units of scope 7": uerr, "Units of an empty prefix": empty, "Units with a nil Runner": none} {
			if !errors.Is(err, ErrUsage) {
				t.Errorf("%s: %s gave %v, want ErrUsage", goos, what, err)
			}
		}
	}
	h := systemHost("windows", "", "", false)
	_, serr := stored(h, "app", System)
	_, uerr := units(t.Context(), h, "app", System, noRun(t))
	if !errors.Is(serr, ErrUsage) || !errors.Is(uerr, ErrUsage) {
		t.Errorf("windows, System, not elevated: Stored gave %v and Units %v, want ErrUsage of both", serr, uerr)
	}
	_, serr = stored(host{goos: "plan9"}, "app", User)
	_, uerr = units(t.Context(), host{goos: "plan9"}, "app", User, noRun(t))
	if !errors.Is(serr, ErrAbsent) || !errors.Is(uerr, ErrAbsent) {
		t.Errorf("on a system with no tool Stored gave %v and Units %v, want ErrAbsent of both", serr, uerr)
	}
}

// TestUnitsIsTheFoldersNamesOfThePrefix: on Linux Units is the names of the .service and .socket files,
// and on macOS of the .plist files, of the scope's first folder that start with the prefix, sorted as
// names, each once and one that Stored takes, and it runs no program. A name with a capital or an @,
// one that is too long with .service on it, a folder, another suffix, another prefix and the scope's
// second folder are left out. A folder that is not there gives none, and one that can't be read is an
// error, which a run of the test on Windows does not check.
//
// What it costs when this fails: a program that removes what Units lists leaves its own units behind
// or removes another's, or takes a folder it may not read for one with nothing installed.
func TestUnitsIsTheFoldersNamesOfThePrefix(t *testing.T) {
	t.Parallel()
	for goos, suffix := range map[string]string{"linux": ".service", "darwin": ".plist"} {
		user, sys, second := t.TempDir(), t.TempDir(), t.TempDir()
		h := systemHost(goos, user, sys, false)
		h.folders = append(h.folders, second)
		write := func(dir string, names ...string) {
			t.Helper()
			for _, n := range names {
				put(t, Plan{Files: []File{{Path: filepath.Join(dir, n), Body: plist(strings.TrimSuffix(n, suffix))}}})
			}
		}
		write(user, "app"+suffix, "app-b"+suffix, "app.a"+suffix, "app-X"+suffix, "app@1"+suffix, "app.socket", "app-lone.socket", "app.txt", "other"+suffix)
		listed := []string{"app", "app-b", "app.a"}
		if goos == "linux" { // the bare name is one the package takes, and the unit's is a byte too long
			write(user, "app"+strings.Repeat("x", nameMax+1-len("app"+suffix))+suffix)
			listed = []string{"app", "app-b", "app-lone", "app.a"}
		}
		write(sys, "app-sys"+suffix)
		write(second, "app-second"+suffix)
		if err := os.Mkdir(filepath.Join(user, "app-dir"+suffix), 0o700); err != nil {
			t.Fatal(err)
		}
		for s, want := range map[Scope][]string{User: listed, System: {"app-sys"}} {
			got, err := units(t.Context(), h, "app", s, noRun(t))
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("%s, scope %d: Units is %q, %v; want %q", goos, s, got, err, want)
			}
			for _, n := range got {
				if p, err := stored(h, n, s); err != nil || (p.Files[0].Body == "") != (n == "app-lone") {
					t.Errorf("%s, scope %d: Stored(%q), which Units gave, is %+v, %v", goos, s, n, p, err)
				}
			}
		}
		if got, err := units(t.Context(), hostOf(goos, filepath.Join(user, "none")), "app", User, noRun(t)); err != nil || len(got) != 0 {
			t.Errorf("%s, with no folder: Units is %q, %v; want none", goos, got, err)
		}
		if here().goos == "windows" { // there a file in the folder's place reads as no folder at all
			continue
		}
		if got, err := units(t.Context(), hostOf(goos, filepath.Join(user, "app.txt")), "app", User, noRun(t)); err == nil || errors.Is(err, ErrUsage) || len(got) != 0 {
			t.Errorf("%s, with a folder that can't be read: Units is %q, %v; want an error of the folder", goos, got, err)
		}
	}
}

// TestUnitsReadsTasksByTheirPlaceInTheListing: on Windows Units runs one schtasks /query /fo csv /nh
// and gives the tasks of the root folder that start with the prefix, sorted, a task with two rows
// once, whatever the display language says around the paths. A listing with no row, with a row that does
// not start with a task's path, or with an exit code but 0, is an error.
//
// What it costs when this fails: on a computer in another language, or once schtasks prints another
// form, a program is told that none of its tasks are there, and leaves each to run for good.
func TestUnitsReadsTasksByTheirPlaceInTheListing(t *testing.T) {
	t.Parallel()
	h := systemHost("windows", "", "", false)
	list := func(out string, code int, failed error) ([]string, [][]string, error) {
		var ran [][]string
		got, err := units(t.Context(), h, "app", User, func(_ context.Context, argv []string) ([]byte, int, error) {
			ran = append(ran, argv)
			return []byte(out), code, failed
		})
		return got, ran, err
	}
	const good = "\"\\app-b\",\"24.12.2026 03:00:00\",\"Bereit\"\r\n" +
		"\"\\app\",\"N/A\",\"Deaktiviert\"\r\n\"\\app\",\"N/A\",\"Deaktiviert\"\r\n" +
		"\"\\App-c\",\"N/A\",\"Bereit\"\r\n\"\\app@1\",\"N/A\",\"Bereit\"\r\n\"\\other\",\"N/A\",\"Bereit\"\r\n" +
		"\"\\app\x95\\\",\"N/A\",\"Bereit\"\r\n" + // a name whose last byte is a \ in code page 932
		"\r\nINFORMATION: Es sind keine Aufgaben verf\x81gbar.\r\n" +
		"\"\\Microsoft\\Windows\\app-d\",\"N/A\",\"Bereit\"\r\n"
	got, ran, err := list(good, 0, nil)
	if err != nil || !slices.Equal(got, []string{"app", "app-b"}) {
		t.Errorf("Units is %q, %v; want app and app-b", got, err)
	}
	if want := [][]string{{"schtasks", "/query", "/fo", "csv", "/nh"}}; !reflect.DeepEqual(ran, want) {
		t.Errorf("Units ran %q, want %q", ran, want)
	}
	if got, _, err := list("\"\\other\",\"N/A\",\"Ready\"\r\n", 0, nil); err != nil || len(got) != 0 {
		t.Errorf("with no task of the prefix Units is %q, %v; want none", got, err)
	}
	for _, r := range []struct {
		out    string
		code   int
		failed error
	}{
		{"", 0, nil},
		{"INFO: There are no scheduled tasks presently available at your access level.\r\n", 0, nil},
		{"\"TaskName\",\"Next Run Time\",\"Status\"\r\n" + good, 0, nil},
		{"\"app\",\"N/A\",\"Ready\"\r\n", 0, nil},
		{"\"\\app\"\r\n", 0, nil},
		{string(File{Body: good, UTF16: true}.Bytes()), 0, nil},
		{good, 1, nil},
		{good, 0, errors.New("no such program")},
	} {
		if got, _, err := list(r.out, r.code, r.failed); err == nil || errors.Is(err, ErrUsage) || len(got) != 0 {
			t.Errorf("a listing of %q with the exit code %d and the error %v: Units is %q, %v; want an error", r.out, r.code, r.failed, got, err)
		}
	}
}
