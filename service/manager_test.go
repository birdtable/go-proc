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

// TestEachSystemsManagerIsTheOneItsPlanAndToolAreFor: on a fake host of each system, the manager
// named for it is the one whose plan Plan renders and whose tool its calls run: systemd on Linux,
// with the unit app.service and systemctl; launchd on macOS, with the plist app.plist and launchctl;
// Task Scheduler on Windows, with a task's XML in no file and schtasks; and none on any other
// system, where rendering and every call are ErrAbsent. Each constant's String is its manager's own
// name, and a value that is none of them is Manager(n).
//
// What it costs when this fails: a caller that branches on the manager writes a launchd label where
// systemd reads a unit, or skips a launchctl step on the one system that needs it.
func TestEachSystemsManagerIsTheOneItsPlanAndToolAreFor(t *testing.T) {
	t.Parallel()
	want := map[string]struct {
		manager    Manager
		name, file string
		tool       string
	}{
		"linux":   {ManagerSystemd, "systemd", "app.service", "systemctl"},
		"darwin":  {ManagerLaunchd, "launchd", "app.plist", "launchctl"},
		"windows": {ManagerTaskScheduler, "Task Scheduler", "", "schtasks"},
		"freebsd": {ManagerNone, "none", "", ""},
		"plan9":   {ManagerNone, "none", "", ""},
		"":        {ManagerNone, "none", "", ""},
	}
	run := func(context.Context, []string) ([]byte, int, error) { return nil, 0, nil }
	for goos, w := range want {
		m := managerOf(goos)
		if m != w.manager || m.String() != w.name {
			t.Errorf("%q: the manager is %d (%s), want %d (%s)", goos, int(m), m, int(w.manager), w.name)
		}
		dir := t.TempDir()
		h := hostOf(goos, dir)
		argv := []string{"/bin/app"}
		if goos == "windows" {
			argv = []string{`C:\app\app.exe`}
		}
		p, err := render(h, Description{Name: "app", Argv: argv})
		if w.manager == ManagerNone {
			if _, terr := toolOf(h, Plan{Name: "app", Files: []File{{Path: filepath.Join(dir, "app")}}}, run, true); !errors.Is(err, ErrAbsent) || !errors.Is(terr, ErrAbsent) {
				t.Errorf("%q: the plan gave %v and the tool %v, want ErrAbsent", goos, err, terr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%q: %v", goos, err)
		}
		if got := filepath.Base(p.Files[0].Path); w.file != "" && got != w.file || w.file == "" && (p.Files[0].Path != "" || !p.Files[0].UTF16) {
			t.Errorf("%q: the plan's file is %q (UTF16 %t), want %q", goos, p.Files[0].Path, p.Files[0].UTF16, w.file)
		}
		tl, err := toolOf(h, p, run, true)
		if err != nil {
			t.Fatalf("%q: %v", goos, err)
		}
		for _, step := range [][]string{tl.install, tl.query, tl.start, tl.restart, tl.halt} {
			if len(step) > 0 && step[0] != w.tool {
				t.Errorf("%q: a step runs %q, want %s", goos, step, w.tool)
			}
		}
	}
	for m, name := range map[Manager]string{ManagerNone: "none", ManagerLaunchd: "launchd", ManagerSystemd: "systemd", ManagerTaskScheduler: "Task Scheduler", -1: "Manager(-1)", 4: "Manager(4)"} {
		if m.String() != name {
			t.Errorf("Manager(%d) is %q, want %q", int(m), m, name)
		}
	}
}

// TestAManagersAnswersAreWhatItsCallsDo: on a fake of each system's tool, each argv that Install,
// Query, Start, Restart, Detail, Remove, Enable, Disable, Stop and Check give the Runner starts with
// the manager's Tool, which is systemctl, launchctl or schtasks; and a unit that Disable turned off
// reads, once it is stopped too, as installed and not enabled where KeepsDisabled is true, on Linux
// and Windows, and as not installed where it is false, on macOS. For ManagerNone and a value that is
// no manager Tool is "" and KeepsDisabled false.
//
// What it costs when this fails: a test's fake stands in for a tool the package never runs, or a
// caller leaves the "off" to a system that forgets it, and shows a unit its user turned off as gone.
func TestAManagersAnswersAreWhatItsCallsDo(t *testing.T) {
	t.Parallel()
	want := map[string]struct {
		tool  string
		keeps bool
	}{"linux": {"systemctl", true}, "darwin": {"launchctl", false}, "windows": {"schtasks", true}}
	yes := func() (bool, error) { return true, nil }
	for goos, w := range want {
		m := managerOf(goos)
		if m.Tool() != w.tool || m.KeepsDisabled() != w.keeps {
			t.Errorf("%s: Tool is %q and KeepsDisabled %t, want %q and %t", m, m.Tool(), m.KeepsDisabled(), w.tool, w.keeps)
		}

		dir := t.TempDir()
		h, p, sys := hostOf(goos, dir), plans(dir)[goos], &system{goos: goos}
		for _, f := range p.Files {
			sys.files = append(sys.files, f.Path)
		}
		_, qerr := query(t.Context(), h, p, sys.run)
		err := errors.Join(qerr, install(t.Context(), h, p, sys.run), start(t.Context(), h, p, sys.run), restart(t.Context(), h, p, sys.run))
		_, derr := detail(t.Context(), h, p, sys.run)
		if err := errors.Join(err, derr, remove(t.Context(), h, p, sys.run)); err != nil {
			t.Errorf("%s: a unit installed, run and removed: %v", m, err)
		}
		ran := sys.ran

		h, p, sys = loginFake(goos, t.TempDir(), User)
		if err := errors.Join(enable(t.Context(), h, p, sys.run), start(t.Context(), h, p, sys.run), disable(t.Context(), h, p, sys.run), stop(t.Context(), h, p, sys.run)); err != nil {
			t.Errorf("%s: a unit enabled, run, disabled and stopped: %v", m, err)
		}
		if st, err := query(t.Context(), h, p, sys.run); err != nil || st.Installed != m.KeepsDisabled() || st.Enabled {
			t.Errorf("%s: a unit disabled and stopped reads %+v, %v; want installed %t, as KeepsDisabled says, and not enabled", m, st, err, m.KeepsDisabled())
		}
		ran = append(ran, sys.ran...)

		h.booted, h.scheduler = yes, yes
		if err := managerRuns(t.Context(), h, User, func(_ context.Context, argv []string) ([]byte, int, error) {
			ran = append(ran, argv)
			return []byte("Version=259\n"), 0, nil
		}); err != nil {
			t.Errorf("%s: Check: %v", m, err)
		}
		if len(ran) < 10 {
			t.Fatalf("%s: the calls ran %q, want 10 or more", m, ran)
		}
		for _, argv := range ran {
			if argv[0] != m.Tool() {
				t.Errorf("%s: a call ran %q, want its Tool, %q, first", m, argv, m.Tool())
			}
		}
	}
	for _, m := range []Manager{ManagerNone, -1, 4} {
		if m.Tool() != "" || m.KeepsDisabled() {
			t.Errorf("%s: Tool is %q and KeepsDisabled %t, want none and false", m, m.Tool(), m.KeepsDisabled())
		}
	}
}

// TestTheBootCommandIsSystemdsAloneAndTheCallersOwnSlice: BootCommand is loginctl enable-linger for
// systemd, and nil for launchd, Task Scheduler, ManagerNone and a value that is no manager; a caller
// that writes in the slice it was given changes no later answer. The task that is rendered for User on
// Windows has a logon trigger and no other, so nothing there starts it at boot.
//
// What it costs when this fails: a person is told to run a command their system does not have, or is
// not told of the one that starts their timer while they are logged out.
func TestTheBootCommandIsSystemdsAloneAndTheCallersOwnSlice(t *testing.T) {
	t.Parallel()
	want := []string{"loginctl", "enable-linger"}
	got := ManagerSystemd.BootCommand()
	if !slices.Equal(got, want) {
		t.Errorf("systemd's BootCommand is %q, want %q", got, want)
	}
	clear(got)
	if again := ManagerSystemd.BootCommand(); !slices.Equal(again, want) {
		t.Errorf("systemd's BootCommand, once a caller wrote in the last one, is %q, want %q", again, want)
	}
	for _, m := range []Manager{ManagerNone, ManagerLaunchd, ManagerTaskScheduler, -1, 4} {
		if got := m.BootCommand(); got != nil {
			t.Errorf("%s: BootCommand is %q, want nil", m, got)
		}
	}
	p, err := render(hostOf("windows", t.TempDir()), Description{Name: "app", Argv: []string{`C:\app\app.exe`}})
	if err != nil {
		t.Fatal(err)
	}
	if body := p.Files[0].Body; !strings.Contains(body, "<Triggers><LogonTrigger><Enabled>true</Enabled></LogonTrigger></Triggers>") {
		t.Errorf("a User task is %q, want a logon trigger alone", body)
	}
}

// TestTheDefaultPATHIsLaunchdsAloneAndNoAnswerElsewhere: DefaultPATH is /usr/bin:/bin:/usr/sbin:/sbin
// for launchd, and no answer, an empty path with ok false, for systemd, Task Scheduler, ManagerNone and
// a value that is no manager. That launchd gives an agent this value is
// TestAnAgentWithNoPATHOfItsOwnGetsTheDefaultPATHOnMacOS's to say, built with -tags live.
//
// What it costs when this fails: a caller builds a unit's PATH from a list the system does not give, so
// the unit runs another program than the one meant, or finds none.
func TestTheDefaultPATHIsLaunchdsAloneAndNoAnswerElsewhere(t *testing.T) {
	t.Parallel()
	for _, w := range []struct {
		m    Manager
		path string
		ok   bool
	}{
		{ManagerLaunchd, "/usr/bin:/bin:/usr/sbin:/sbin", true},
		{ManagerSystemd, "", false},
		{ManagerTaskScheduler, "", false},
		{ManagerNone, "", false},
		{-1, "", false},
		{4, "", false},
	} {
		if path, ok := w.m.DefaultPATH(); path != w.path || ok != w.ok {
			t.Errorf("%s: DefaultPATH is %q, %t, want %q, %t", w.m, path, ok, w.path, w.ok)
		}
	}
}

// TestHostManagerIsTheManagerOfThisSystemsPlanAndInstall: on this system, HostManager names the manager
// whose plan Description.Plan renders and whose tool Install runs: systemd with the unit
// app.service and systemctl, launchd with the plist app.plist and launchctl, Task Scheduler with a
// task's XML in no file and schtasks, or none, where Plan and Install are ErrAbsent and nothing
// runs.
//
// What it costs when this fails: a caller that asks HostManager gets one system's answer while Install
// drives another's tool, and writes a unit, a label or a task the manager never reads.
func TestHostManagerIsTheManagerOfThisSystemsPlanAndInstall(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	d := Description{Name: "app", Argv: []string{exe}}
	p, perr := d.Plan()
	h := here()
	h.folders, h.err = []string{t.TempDir()}, nil
	var ran [][]string
	run := func(_ context.Context, argv []string) ([]byte, int, error) {
		ran = append(ran, argv)
		return nil, 1, nil
	}
	local, lerr := render(h, d)
	var ierr error
	if lerr == nil {
		ierr = install(t.Context(), h, local, run)
	} else {
		ierr = install(t.Context(), h, Plan{Name: "app", Files: []File{{Path: filepath.Join(h.folders[0], "app")}}}, run)
	}
	var file, tool string
	switch m := HostManager(); m {
	case ManagerSystemd:
		file, tool = "app.service", "systemctl"
	case ManagerLaunchd:
		file, tool = "app.plist", "launchctl"
	case ManagerTaskScheduler:
		tool = "schtasks"
	case ManagerNone:
		if !errors.Is(perr, ErrAbsent) || !errors.Is(lerr, ErrAbsent) || !errors.Is(ierr, ErrAbsent) || len(ran) != 0 {
			t.Fatalf("HostManager is none, and Plan gave %v, the render %v, Install %v after running %q; want ErrAbsent and nothing run", perr, lerr, ierr, ran)
		}
		return
	default:
		t.Fatalf("HostManager is %s", m)
	}
	if perr != nil || lerr != nil {
		t.Fatalf("HostManager is %s, and Plan gave %v and the render %v", HostManager(), perr, lerr)
	}
	for _, q := range []Plan{p, local} {
		if got := filepath.Base(q.Files[0].Path); file != "" && got != file || file == "" && (q.Files[0].Path != "" || !q.Files[0].UTF16) {
			t.Errorf("HostManager is %s, and the plan's file is %q (UTF16 %t), want %q", HostManager(), q.Files[0].Path, q.Files[0].UTF16, file)
		}
	}
	if len(ran) == 0 {
		t.Fatalf("HostManager is %s, and Install ran nothing (%v)", HostManager(), ierr)
	}
	for _, argv := range ran {
		if argv[0] != tool {
			t.Errorf("HostManager is %s, and Install ran %q, want %s", HostManager(), argv, tool)
		}
	}
}
