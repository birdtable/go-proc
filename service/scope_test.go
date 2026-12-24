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

// systemHost is a host of goos whose User folder is user and whose System folder is sys, with the
// caller an administrator or not.
func systemHost(goos, user, sys string, admin bool) host {
	h := hostOf(goos, user)
	h.system, h.admin, h.elevated = []string{sys}, admin, admin
	if goos == "windows" {
		h.folders, h.system = []string{}, []string{}
	}
	return h
}

// systemPlans is plans(dir) with each plan's Scope System.
func systemPlans(dir string) map[string]Plan {
	ps := plans(dir)
	for goos, p := range ps {
		p.Scope = System
		ps[goos] = p
	}
	return ps
}

// TestASystemPlanRunsTheSystemsManagerWithTheseArguments: on a fake of each system's tool, a System
// plan's install, query, start, restart, stop, start again, detail and removal by an administrator
// run systemctl with no
// --user on Linux, launchctl in the system domain on macOS, and on Windows the argv a User plan's
// does; its files are written in the System folder and removed from it.
//
// What it costs when this fails: a unit meant for the computer is enabled in the caller's user
// manager or login session, where it stops at logout, or its enable links are looked for in the
// user's folder and left behind.
func TestASystemPlanRunsTheSystemsManagerWithTheseArguments(t *testing.T) {
	t.Parallel()
	show := []string{"systemctl", "show", "-p", "LoadState,UnitFileState,ActiveState", "app.timer"}
	reload := []string{"systemctl", "daemon-reload"}
	lprint, ldis := []string{"launchctl", "print", "system/com.example.app"}, []string{"launchctl", "print-disabled", "system"}
	task := []string{"schtasks", "/query", "/tn", "app-sweep", "/xml"}
	want := map[string][][]string{
		"linux": {
			reload, {"systemctl", "enable", "--now", "app.timer"}, show,
			show,
			{"systemctl", "start", "app.timer"},
			{"systemctl", "restart", "app.timer"},
			{"systemctl", "stop", "app.timer", "app.service"},
			{"systemctl", "start", "app.timer"},
			{"systemctl", "show", "-p", "LoadState,UnitFileState,ActiveState,SubState,Result,MainPID,FragmentPath", "app.timer"},
			show, {"systemctl", "stop", "app.timer"}, {"systemctl", "disable", "app.timer"}, reload, show,
		},
		"darwin": {
			ldis, lprint, {"launchctl", "bootstrap", "system", "<dir>/com.example.app.plist"}, lprint,
			lprint, ldis,
			{"launchctl", "kickstart", "system/com.example.app"},
			{"launchctl", "kickstart", "-k", "system/com.example.app"}, lprint,
			lprint, {"launchctl", "bootout", "system/com.example.app"}, lprint,
			{"launchctl", "kickstart", "system/com.example.app"}, {"launchctl", "bootstrap", "system", "<dir>/com.example.app.plist"}, {"launchctl", "kickstart", "system/com.example.app"},
			lprint, ldis,
			lprint, {"launchctl", "bootout", "system", "<dir>/com.example.app.plist"}, lprint, lprint,
		},
		"windows": {
			{"schtasks", "/create", "/tn", "app-sweep", "/xml", "<tmp>/task.xml", "/f"}, task,
			task,
			{"schtasks", "/run", "/tn", "app-sweep"},
			{"schtasks", "/end", "/tn", "app-sweep"}, {"schtasks", "/run", "/tn", "app-sweep"},
			{"schtasks", "/end", "/tn", "app-sweep"}, {"schtasks", "/run", "/tn", "app-sweep"},
			task,
			task, {"schtasks", "/delete", "/tn", "app-sweep", "/f"}, task,
		},
	}
	for goos, wants := range want {
		user, dir := t.TempDir(), t.TempDir()
		h, p := systemHost(goos, user, dir, true), systemPlans(dir)[goos]
		sys := &system{goos: goos, session: "system"}
		for _, f := range p.Files {
			sys.files = append(sys.files, f.Path)
		}
		ctx := t.Context()
		if err := install(ctx, h, p, sys.run); err != nil {
			t.Errorf("%s, install: %v", goos, err)
		}
		for _, f := range p.Files {
			if b, err := os.ReadFile(f.Path); goos != "windows" && (err != nil || string(b) != f.Body) {
				t.Errorf("%s: %s holds %q (%v) after the install, want %q", goos, f.Path, b, err, f.Body)
			}
		}
		st, qerr := query(ctx, h, p, sys.run)
		d, derr := Details{}, errors.Join(start(ctx, h, p, sys.run), restart(ctx, h, p, sys.run), stop(ctx, h, p, sys.run), start(ctx, h, p, sys.run))
		if derr == nil {
			d, derr = detail(ctx, h, p, sys.run)
		}
		if err := errors.Join(qerr, derr, remove(ctx, h, p, sys.run)); err != nil || !st.Installed || !d.Installed {
			t.Errorf("%s: %v; query %+v, detail %+v, want both installed", goos, err, st, d)
		}
		got := slices.Clone(sys.ran)
		for i := range got {
			got[i] = slices.Clone(got[i])
			for j := range got[i] {
				got[i][j] = strings.Replace(got[i][j], dir+string(filepath.Separator), "<dir>/", 1)
				if taskXML(got[i][j]) {
					got[i][j] = "<tmp>/task.xml"
				}
			}
		}
		if !slices.EqualFunc(got, wants, slices.Equal) {
			t.Errorf("%s ran\n%q\nwant\n%q", goos, got, wants)
		}
		for _, d := range []string{user, dir} {
			if left, err := os.ReadDir(d); err != nil || len(left) != 0 {
				t.Errorf("%s: %s holds %v (%v) after the removal", goos, d, left, err)
			}
		}
	}
}

// TestASystemPlanIsRefusedToACallerWhoIsNotAnAdministrator: on each system, Install, Remove, Enable,
// Disable, Start, Stop and Restart of a System plan by a caller who is neither root nor elevated are an ErrUsage
// refusal that names the rights wanted, and run no tool and write no file; Query and Detail are
// refused so on Windows alone, and run on Linux and macOS, where the tool answers any caller.
//
// What it costs when this fails: a caller without the rights writes half a unit before the tool
// refuses it, or on Windows reads a task it may not read as one the system does not hold.
func TestASystemPlanIsRefusedToACallerWhoIsNotAnAdministrator(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"linux", "darwin", "windows"} {
		user, dir := t.TempDir(), t.TempDir()
		h, p := systemHost(goos, user, dir, false), systemPlans(dir)[goos]
		sys := &system{goos: goos, session: "system"}
		ctx := t.Context()
		_, qerr := query(ctx, h, p, sys.run)
		_, derr := detail(ctx, h, p, sys.run)
		calls := map[string]error{
			"install": install(ctx, h, p, sys.run), "remove": remove(ctx, h, p, sys.run),
			"start": start(ctx, h, p, sys.run), "restart": restart(ctx, h, p, sys.run),
			"stop": stop(ctx, h, p, sys.run), "query": qerr, "detail": derr,
			"enable": enable(ctx, h, p, sys.run), "disable": disable(ctx, h, p, sys.run),
		}
		read := 0
		for call, err := range calls {
			if goos != "windows" && (call == "query" || call == "detail") {
				if err != nil {
					t.Errorf("%s, %s by a caller who is not root: %v, want the tool's answer", goos, call, err)
				}
				read++
				continue
			}
			want := "root"
			if goos == "windows" {
				want = "elevated"
			}
			if !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), want) {
				t.Errorf("%s, %s by a caller who is not an administrator: %v, want an ErrUsage refusal naming %s", goos, call, err, want)
			}
		}
		if len(sys.ran) != read {
			t.Errorf("%s: the tool ran %q, want only the %d reads", goos, sys.ran, read)
		}
		for _, d := range []string{user, dir} {
			if left, err := os.ReadDir(d); err != nil || len(left) != 0 {
				t.Errorf("%s: a refused plan wrote into %s: %v (%v)", goos, d, left, err)
			}
		}
	}
}

// TestAWindowsInstallIsRefusedToATokenElevatedWithoutAdministrators: on Windows, an install and an
// enable of a User plan and of a System plan by a caller whose token is elevated without the Administrators
// group is an ErrUsage refusal that names the group, and writes nothing and runs no schtasks.
//
// What it costs when this fails: the User install writes task.xml in the user's own folder, which
// the same user's token that is not elevated may rewrite, with a Principal of the user at
// HighestAvailable, before the elevated schtasks reads it: a task with the group's privileges.
func TestAWindowsInstallIsRefusedToATokenElevatedWithoutAdministrators(t *testing.T) {
	t.Parallel()
	for scope, p := range map[string]Plan{"User": plans(t.TempDir())["windows"], "System": systemPlans(t.TempDir())["windows"]} {
		ran := 0
		run := func(context.Context, []string) ([]byte, int, error) { ran++; return nil, 0, nil }
		h := systemHost("windows", "", "", false)
		h.elevated = true
		h.staged = func(dir string) { t.Errorf("%s: the install went on to write in %s", scope, dir) }
		at := p
		at.Files = loginPlans("", p.Scope)["windows"].Files
		for call, err := range map[string]error{"install": install(t.Context(), h, p, run), "enable": enable(t.Context(), h, at, run)} {
			if !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), "without the Administrators group") {
				t.Errorf("%s: the %s by a token elevated without Administrators gave %v, want an ErrUsage refusal naming the group", scope, call, err)
			}
		}
		if ran != 0 {
			t.Errorf("%s: schtasks ran %d times, want none", scope, ran)
		}
	}
}

// TestAPlansFilesAreInTheFoldersOfItsScope: a System plan whose files are in the User folder, a
// User plan whose files are in the System folder, and a plan whose Scope is neither are refused
// before anything runs, by an administrator too.
//
// What it costs when this fails: root writes a unit into a user's folder, or a user's unit into the
// computer's, where the other manager reads it.
func TestAPlansFilesAreInTheFoldersOfItsScope(t *testing.T) {
	t.Parallel()
	never := func(context.Context, []string) ([]byte, int, error) {
		t.Error("a refused plan ran the tool")
		return nil, 0, nil
	}
	for _, goos := range []string{"linux", "darwin"} {
		user, dir := t.TempDir(), t.TempDir()
		h := systemHost(goos, user, dir, true)
		inUser, inSystem, odd := systemPlans(user)[goos], plans(dir)[goos], plans(user)[goos]
		odd.Scope = 2
		for what, p := range map[string]Plan{"a System plan in the User folder": inUser, "a User plan in the System folder": inSystem, "a plan of Scope 2": odd} {
			if err := install(t.Context(), h, p, never); !errors.Is(err, ErrUsage) {
				t.Errorf("%s, %s: %v, want ErrUsage", goos, what, err)
			}
		}
	}
	if _, err := query(t.Context(), systemHost("windows", "", "", true), Plan{Name: "app", Scope: -1, Files: []File{{Body: "<Task/>"}}}, never); !errors.Is(err, ErrUsage) {
		t.Errorf("windows, a plan of Scope -1: %v, want ErrUsage", err)
	}
}

// TestSystemFoldersAreTheSystemManagersOwn: SystemFolders on each system is the folders its system
// manager reads, and ErrAbsent on a system with no tool.
//
// What it costs when this fails: a System plan is refused in the folder its manager reads, or let
// into one it does not.
func TestSystemFoldersAreTheSystemManagersOwn(t *testing.T) {
	t.Parallel()
	want := map[string][]string{
		"linux":   {"/etc/systemd/system", "/run/systemd/system"},
		"darwin":  {"/Library/LaunchDaemons"},
		"windows": {},
		"plan9":   nil,
	}
	for goos, w := range want {
		if got := systemFoldersOf(goos); !slices.Equal(got, w) || (got == nil) != (w == nil) {
			t.Errorf("%s: %q, want %q", goos, got, w)
		}
	}
	if _, err := SystemFolders(); hasTool(here().goos) != (err == nil) {
		t.Errorf("SystemFolders on %s: %v", here().goos, err)
	}
}
