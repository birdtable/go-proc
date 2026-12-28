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

// TestCheckIsNilWhereTheManagerAnsweredAndANoOnlyWhereItIsNotRunning: on a fake of each system,
// Check is nil where the scope's manager runs and answered; matches ErrNotRunning where systemd is not
// the init, where systemctl --user exits 1 and the user's manager has no socket, where launchd has no
// login session of the account, and where the Task Scheduler service does not run; and is any other
// error, which matches neither ErrNotRunning nor ErrAbsent, where the answer could not be read: a look
// or a query that failed, a tool that could not be run, another exit code, an exit 0 with no Version,
// and an exit 1 with the manager's socket there or not to be looked at. A tool runs for User on Linux,
// once systemd is known to be the init, and on macOS, with the arguments here, and for nothing else.
//
// What it costs when this fails: a program tells a person that their system runs no systemd when
// nobody could look, or installs a unit for a manager that is not there.
func TestCheckIsNilWhereTheManagerAnsweredAndANoOnlyWhereItIsNotRunning(t *testing.T) {
	t.Parallel()
	type answer struct {
		out  string
		code int
		err  error
	}
	const (
		yes = iota
		no
		unread
	)
	broken := errors.New("broken")
	says := func(on bool, err error) func() (bool, error) { return func() (bool, error) { return on, err } }
	dir := t.TempDir()
	none, socket := filepath.Join(dir, "none"), filepath.Join(dir, "private")
	if err := os.WriteFile(socket, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	linux := func(booted func() (bool, error), private ...string) host {
		return host{goos: "linux", uid: 501, booted: booted, private: private}
	}
	windows := func(scheduler func() (bool, error)) host { return host{goos: "windows", scheduler: scheduler} }
	mac := host{goos: "darwin", uid: 501}
	show := []string{"systemctl", "--user", "show", "-p", "Version"}
	list := []string{"launchctl", "print-disabled", "gui/501"}
	rows := []struct {
		what string
		h    host
		s    Scope
		tool answer
		argv []string // what is run, or none
		want int
	}{
		{"linux, system, systemd is the init", linux(says(true, nil), none), System, answer{}, nil, yes},
		{"linux, system, systemd is not the init", linux(says(false, nil), none), System, answer{}, nil, no},
		{"linux, system, the init could not be read", linux(says(false, broken), none), System, answer{}, nil, unread},
		{"linux, user, systemd is not the init", linux(says(false, nil), none), User, answer{}, nil, no},
		{"linux, user, the init could not be read", linux(says(false, broken), none), User, answer{}, nil, unread},
		{"linux, user, the manager answers", linux(says(true, nil), none), User, answer{out: "Version=257.9\n"}, show, yes},
		{"linux, user, an answer with no Version", linux(says(true, nil), none), User, answer{out: "\n"}, show, unread},
		{"linux, user, an answer with an empty Version", linux(says(true, nil), none), User, answer{out: "Version=\n"}, show, unread},
		{"linux, user, not reached and no socket", linux(says(true, nil), none, none), User, answer{out: "Failed to connect", code: 1}, show, no},
		{"linux, user, not reached and a socket in the second folder", linux(says(true, nil), none, socket), User, answer{code: 1}, show, unread},
		{"linux, user, not reached and a socket not to be looked at", linux(says(true, nil), filepath.Join(dir, "a\x00b")), User, answer{code: 1}, show, unread},
		{"linux, user, another exit code", linux(says(true, nil), none), User, answer{code: 4}, show, unread},
		{"linux, user, no systemctl to run", linux(says(true, nil), none), User, answer{err: broken}, show, unread},
		{"macOS, system", mac, System, answer{}, nil, yes},
		{"macOS, user, launchd has the session", mac, User, answer{out: "disabled services = {\n}\n"}, list, yes},
		{"macOS, user, launchd has no such session", mac, User, answer{code: 112}, list, no},
		{"macOS, user, the domain does not take the call", mac, User, answer{code: 125}, list, unread},
		{"macOS, user, no launchctl to run", mac, User, answer{err: broken}, list, unread},
		{"windows, system, the service runs", windows(says(true, nil)), System, answer{}, nil, yes},
		{"windows, user, the service runs", windows(says(true, nil)), User, answer{}, nil, yes},
		{"windows, system, the service does not run", windows(says(false, nil)), System, answer{}, nil, no},
		{"windows, user, the service does not run", windows(says(false, nil)), User, answer{}, nil, no},
		{"windows, user, the service could not be read", windows(says(false, broken)), User, answer{}, nil, unread},
	}
	for _, r := range rows {
		var ran [][]string
		err := managerRuns(t.Context(), r.h, r.s, func(_ context.Context, argv []string) ([]byte, int, error) {
			ran = append(ran, argv)
			return []byte(r.tool.out), r.tool.code, r.tool.err
		})
		got := unread
		switch {
		case err == nil:
			got = yes
		case errors.Is(err, ErrNotRunning):
			got = no
		}
		if got != r.want || errors.Is(err, ErrAbsent) || errors.Is(err, ErrUsage) {
			t.Errorf("%s: %v", r.what, err)
		}
		if len(ran) > 1 || (len(ran) == 1) != (r.argv != nil) || (len(ran) == 1 && !slices.Equal(ran[0], r.argv)) {
			t.Errorf("%s: ran %q, want %q", r.what, ran, r.argv)
		}
	}
	if len(rows) != 23 {
		t.Fatalf("%d rows", len(rows))
	}
}

// TestCheckNamesARemedyWhereTheCauseIsKnownAndNoneElsewhere: on a fake of each system, the error of
// Check for User names what to do where the cause is known: to set XDG_RUNTIME_DIR to the account's own
// folder, where the socket is there and the variable is not set, or is another folder with no socket
// seen in it; to log in or enable lingering, where no socket is there; to log in at the Mac's screen,
// where launchd has no session of the account; and to run as the account logged in, where launchctl
// exits 125 for root. It names none where the variable is the account's folder, where both folders have
// a socket, where a look failed, for another account's exit 125, where systemd is not the init, and on
// Windows. Only no socket and no session match ErrNotRunning.
//
// What it costs when this fails: a person under cron is told only that an answer could not be read, or
// one whose manager died is told to set a variable that is right already.
func TestCheckNamesARemedyWhereTheCauseIsKnownAndNoneElsewhere(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := func(folder string, there bool) string {
		t.Helper()
		socket := filepath.Join(dir, folder, "systemd", "private")
		if there {
			if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(socket, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return socket
	}
	own, other, none := at("own", true), at("other", true), at("none", false)
	folder := func(socket string) string { return filepath.Dir(filepath.Dir(socket)) }
	unseen := filepath.Join(dir, "a\x00b", "systemd", "private")
	yes := func() (bool, error) { return true, nil }
	no := func() (bool, error) { return false, nil }
	linux := func(runtime string, private ...string) host {
		return host{goos: "linux", uid: 501, booted: yes, runtime: runtime, private: private}
	}
	set, login, screen, account := "set it to "+folder(own)+",", "loginctl enable-linger", "at this Mac's screen", "not as root"
	for _, r := range []struct {
		what   string
		h      host
		code   int
		remedy string // "" is none
		down   bool   // it matches ErrNotRunning
	}{
		{"the variable not set, the socket there", linux("", own), 1, set, false},
		{"the variable another folder with no socket", linux(folder(none), none, own), 1, set, false},
		{"the variable a folder that can't be looked at", linux(folder(unseen), unseen, own), 1, set, false},
		{"the variable the account's folder, the socket there", linux(folder(own), own), 1, "", false},
		{"a socket in both folders", linux(folder(other), other, own), 1, "", false},
		{"a look that failed and no socket", linux(folder(unseen), unseen, none), 1, "", false},
		{"no socket", linux("", none), 1, login, true},
		{"systemd not the init", host{goos: "linux", uid: 501, booted: no}, 1, "", true},
		{"macOS, no session", host{goos: "darwin", uid: 501}, 112, screen, true},
		{"macOS, root", host{goos: "darwin"}, 125, account, false},
		{"macOS, exit 125 for another account", host{goos: "darwin", uid: 501}, 125, "", false},
		{"macOS, another exit for root", host{goos: "darwin"}, 1, "", false},
		{"Windows, the service does not run", host{goos: "windows", scheduler: no}, 0, "", true},
	} {
		err := managerRuns(t.Context(), r.h, User, func(context.Context, []string) ([]byte, int, error) { return []byte("said"), r.code, nil })
		if err == nil || errors.Is(err, ErrNotRunning) != r.down {
			t.Errorf("%s: %v; want an error that matches ErrNotRunning: %t", r.what, err, r.down)
			continue
		}
		for _, remedy := range []string{"set it to", login, screen, account} {
			if want := r.remedy != "" && strings.HasPrefix(r.remedy, remedy); strings.Contains(err.Error(), remedy) != want {
				t.Errorf("%s: the error names the remedy %q: %t, want %t: %v", r.what, remedy, !want, want, err)
			}
		}
		if !strings.Contains(err.Error(), r.remedy) {
			t.Errorf("%s: the error does not say %q: %v", r.what, r.remedy, err)
		}
	}
}

// TestCheckRefusesAScopeOrARunnerItCannotUseAndIsErrAbsentWithNoManager: on Linux, macOS and Windows a
// scope that is neither User nor System, and a nil runner in either scope, are refused with ErrUsage,
// which does not match ErrNotRunning, and nothing is asked; and on a system with no manager Check is
// ErrAbsent in either scope, and does not match ErrNotRunning. The exported call does the same here.
//
// What it costs when this fails: a program that passes a scope it made up is told a manager runs, or
// one on FreeBSD that its manager is down, and waits for it.
func TestCheckRefusesAScopeOrARunnerItCannotUseAndIsErrAbsentWithNoManager(t *testing.T) {
	t.Parallel()
	asked := 0
	run := func(context.Context, []string) ([]byte, int, error) { asked++; return nil, 0, nil }
	look := func() (bool, error) { asked++; return true, nil }
	for _, goos := range []string{"linux", "darwin", "windows"} {
		h := host{goos: goos, uid: 501, booted: look, scheduler: look}
		for what, err := range map[string]error{
			"a scope of -1":           managerRuns(t.Context(), h, -1, run),
			"a scope of 2":            managerRuns(t.Context(), h, System+1, run),
			"a nil runner for User":   managerRuns(t.Context(), h, User, nil),
			"a nil runner for System": managerRuns(t.Context(), h, System, nil),
		} {
			if !errors.Is(err, ErrUsage) || errors.Is(err, ErrNotRunning) {
				t.Errorf("%s, %s: %v, want ErrUsage", goos, what, err)
			}
		}
	}
	for _, goos := range []string{"freebsd", "plan9", ""} {
		for _, s := range []Scope{User, System} {
			if err := managerRuns(t.Context(), host{goos: goos, booted: look, scheduler: look}, s, run); !errors.Is(err, ErrAbsent) || errors.Is(err, ErrNotRunning) {
				t.Errorf("%q, scope %d: %v, want ErrAbsent", goos, s, err)
			}
		}
	}
	want := ErrUsage
	if !hasTool(here().goos) {
		want = ErrAbsent
	}
	if err := Check(t.Context(), System+1, run); !errors.Is(err, want) {
		t.Errorf("Check of a scope of 2 on %s: %v, want %v", here().goos, err, want)
	}
	if asked != 0 {
		t.Errorf("%d looks or runs, want none", asked)
	}
}

// TestTheUsersSocketIsLookedForWhereSystemctlLooksAndWhereLogindPutsIt: the paths of the socket of the
// user's systemd manager are beneath XDG_RUNTIME_DIR, when that is set, and beneath /run/user/<uid>,
// which is given once when the two are one folder.
//
// What it costs when this fails: a caller with no XDG_RUNTIME_DIR, as under sudo or cron, is told that
// a manager which runs does not.
func TestTheUsersSocketIsLookedForWhereSystemctlLooksAndWhereLogindPutsIt(t *testing.T) {
	t.Parallel()
	own := filepath.FromSlash("/run/user/501/systemd/private")
	for _, r := range []struct {
		xdg  string
		want []string
	}{
		{"", []string{own}},
		{"/run/user/501", []string{own}},
		{"/run/user/501/", []string{own}},
		{"/tmp/x", []string{filepath.FromSlash("/tmp/x/systemd/private"), own}},
	} {
		if got := privateSockets(r.xdg, 501); !slices.Equal(got, r.want) {
			t.Errorf("XDG_RUNTIME_DIR %q: %q, want %q", r.xdg, got, r.want)
		}
	}
}
