//go:build live

package service

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-testkit"
)

// loginUnit is a made-up unit with something to start it at login, whose program runs until it is
// ended, and what tells whether it runs.
type loginUnit struct {
	p    Plan
	run  Runner
	pids string // on Windows, the file each run of the program adds its pid to
}

// newLoginUnit is a loginUnit of the user's scope, not installed yet and removed after the test: on
// Linux and macOS runningPlan's, on macOS with RunAtLoad and KeepAlive, so that launchd runs it as
// soon as it is bootstrapped; on Windows a Description's own task.
func newLoginUnit(t *testing.T) loginUnit {
	t.Helper()
	p, run := runningPlan(t)
	u := loginUnit{p: p, run: run}
	switch here().goos {
	case "darwin":
		u.p = launchdPlan(p.Name, filepath.Dir(p.Files[0].Path), "/bin/sleep", "600", true)
	case "windows":
		shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		u.pids = filepath.Join(t.TempDir(), "pids")
		var err error
		u.p, err = Description{Name: p.Name, Argv: []string{shell, "-NoProfile", "-NonInteractive", "-Command",
			"Add-Content -LiteralPath '" + u.pids + "' -Value $PID; Start-Sleep -Seconds 600"}}.Plan()
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		if err := Remove(ctx, u.p, u.run); err != nil {
			t.Errorf("the made-up unit %s could not be removed after the test: %v", u.p.Name, err)
		}
		for _, pid := range u.ran(t) {
			_, _, _ = u.run(ctx, []string{"taskkill.exe", "/F", "/PID", strconv.Itoa(pid)})
		}
	})
	return u
}

// ran is the pid of each run of the task so far, the first one first; none on another system.
func (u loginUnit) ran(t *testing.T) []int {
	t.Helper()
	b, err := os.ReadFile(u.pids)
	if err != nil {
		return nil // no run yet, or the program is writing it
	}
	var pids []int
	for f := range strings.FieldsSeq(string(b)) {
		pid, err := strconv.Atoi(f)
		if err != nil {
			t.Fatalf("the pids file holds %q", b)
		}
		pids = append(pids, pid)
	}
	return pids
}

// now is the pid of the unit's program, 0 when none runs.
func (u loginUnit) now(t *testing.T) int {
	t.Helper()
	if here().goos != "windows" {
		d, err := Detail(t.Context(), u.p, u.run)
		if err != nil {
			t.Fatalf("Detail: %v", err)
		}
		return d.PID
	}
	pids := u.ran(t)
	if len(pids) == 0 {
		return 0
	}
	last := pids[len(pids)-1]
	out, _, err := u.run(t.Context(), []string{"tasklist.exe", "/NH", "/FO", "CSV", "/FI", "PID eq " + strconv.Itoa(last)})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte(`"`+strconv.Itoa(last)+`"`)) {
		return 0
	}
	return last
}

// runs waits up to 40 seconds, every 100ms, for the unit to run a program that is not the pid not,
// and gives its pid.
func (u loginUnit) runs(t *testing.T, step string, not int) int {
	t.Helper()
	pid := 0
	if !within(40*time.Second, func() bool { pid = u.now(t); return pid != 0 && pid != not }) {
		t.Fatalf("after %s the unit ran no program other than %d in 40 seconds", step, not)
	}
	return pid
}

// within asks held every 100ms, for at most limit, and says whether it came to be true.
func within(limit time.Duration, held func() bool) bool {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for end := time.Now().Add(limit); time.Now().Before(end); <-tick.C {
		if held() {
			return true
		}
	}
	return false
}

// stays reads for 3 seconds, every 100ms, that the unit's program is pid, 0 for none: an end or a
// start the tool was told of can come after it answered.
func (u loginUnit) stays(t *testing.T, step string, pid int) {
	t.Helper()
	got := pid
	if within(3*time.Second, func() bool { got = u.now(t); return got != pid }) {
		t.Fatalf("after %s the unit's program is %d, want %d as before it", step, got, pid)
	}
}

// reads fails the test unless Query and Detail read the unit as installed and enabled as told.
func (u loginUnit) reads(t *testing.T, step string, installed, enabled bool) {
	t.Helper()
	st, qerr := Query(t.Context(), u.p, u.run)
	d, derr := Detail(t.Context(), u.p, u.run)
	if qerr != nil || derr != nil || st.Installed != installed || st.Enabled != enabled || d.Installed != installed || d.Enabled != enabled {
		t.Fatalf("after %s Query reads %+v (%v) and Detail %+v (%v); want installed %t and enabled %t", step, st, qerr, d, derr, installed, enabled)
	}
}

// TestAMadeUpUnitIsSetToStartAtLoginAndNotWithNothingStartedOrStopped: built with -tags live, on this
// system's own tool in the user's scope, Disable of a made-up unit the system does not hold is no
// error and installs nothing. Enable of it reads installed and enabled, and for 3 seconds nothing
// runs; Stop of it is then no error, and Start runs it. Disable while it runs, twice, reads installed
// and not enabled, and Enable again enabled, its program the same pid for 3 seconds after each. After
// a Disable while it runs, Install reads enabled, with the same pid on Linux and Windows and another
// on macOS, which it restarts; Stop ends the program, and leaves the unit installed on Linux and
// Windows and nothing on macOS, where Start is then an error; Enable and Start run it again; and Remove
// leaves no unit, and on Linux and macOS no program. It is removed after the test whatever the test
// found. On a system with no tool both calls are ErrAbsent.
//
// What it costs when this fails: a person who turns "start at login" off loses the program they use,
// one who turns it on has a second one started, or the program is there at the next login, or is not,
// against what they set.
func TestAMadeUpUnitIsSetToStartAtLoginAndNotWithNothingStartedOrStopped(t *testing.T) {
	t.Parallel()
	if !hasTool(here().goos) {
		p, run := livePlan(t)
		for i, err := range []error{Enable(t.Context(), p, run), Disable(t.Context(), p, run)} {
			if !errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("call %d on %s gave %v, want ErrAbsent", i, here().goos, err)
			}
		}
		return
	}
	u := newLoginUnit(t)
	mac := here().goos == "darwin"
	do := func(step string, call func(context.Context, Plan, Runner) error) {
		t.Helper()
		if err := call(t.Context(), u.p, u.run); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
	}

	do("Disable of a unit not installed", Disable)
	u.reads(t, "Disable of a unit not installed", false, false)
	do("Enable", Enable)
	u.reads(t, "Enable", true, true)
	u.stays(t, "Enable", 0)
	do("Stop of a unit enabled and never run", Stop)
	u.reads(t, "Stop of a unit enabled and never run", true, true)
	do("Start after Enable", Start)
	pid := u.runs(t, "Start after Enable", 0)

	for _, step := range []string{"Disable while it runs", "Disable again"} {
		do(step, Disable)
		u.reads(t, step, true, false)
		u.stays(t, step, pid)
	}
	do("Enable while it runs", Enable)
	u.reads(t, "Enable while it runs", true, true)
	u.stays(t, "Enable while it runs", pid)

	do("Disable before an Install", Disable)
	do("Install after Disable", Install)
	u.reads(t, "Install after Disable", true, true)
	if mac {
		pid = u.runs(t, "Install after Disable", pid)
	} else {
		u.stays(t, "Install after Disable", pid)
	}

	do("Disable before a Stop", Disable)
	do("Stop after Disable", Stop)
	if !within(20*time.Second, func() bool { return u.now(t) == 0 }) {
		t.Fatalf("after Disable and Stop the unit's program %d is still there after 20 seconds", pid)
	}
	u.reads(t, "Stop after Disable", !mac, false)
	if mac {
		if err := Start(t.Context(), u.p, u.run); err == nil || !strings.Contains(err.Error(), "Install the plan") {
			t.Errorf("Start after Disable and Stop: %v, want an error that names Install", err)
		}
	}
	do("Enable after Stop", Enable)
	do("Start after Enable and Stop", Start)
	pid = u.runs(t, "Start after Enable and Stop", pid)

	do("Disable before a Remove", Disable)
	do("Remove after Disable", Remove)
	u.reads(t, "Remove after Disable", false, false)
	if here().goos != "windows" {
		goneWhen(t, u.run, pid, "Remove after Disable")
	}
}

// TestALinuxSocketServiceIsSetToStartAtLoginAndNotWithItsSocket: built with -tags live, on systemd's
// user manager, Enable of a made-up service of activated with a path socket has systemd answer enabled
// for the service and for its socket unit, and a connection to the path is refused. Started, a
// connection is answered. Disable while it runs has systemd answer disabled for both, and a connection
// is answered still. Enabled again, and then disabled by a plan of the Description with no socket,
// both are disabled, and a connection is answered still. It is removed after the test whatever the
// test found. Another system checks nothing, and one with no user manager skips, with the reason.
//
// What it costs when this fails: a service set not to start at login has its socket listen from the
// next login on, and the first connection starts it; or Enable leaves the service with no socket.
func TestALinuxSocketServiceIsSetToStartAtLoginAndNotWithItsSocket(t *testing.T) {
	t.Parallel()
	if here().goos != "linux" {
		return
	}
	run := realTool("XDG_RUNTIME_DIR=/run/user/" + strconv.Itoa(os.Getuid()))
	if out, code, err := run(t.Context(), []string{"systemctl", "--user", "show-environment"}); code != 0 || err != nil {
		t.Skipf("this system has no user manager for systemctl --user to reach (exit %d, %v): %s", code, err, bytes.TrimSpace(out))
	}
	dir := testkit.ShortDir(t)
	name, log, sock := "app-"+liveID(t), filepath.Join(dir, "log"), filepath.Join(dir, "1.sock")
	// The runtime folder of the user's manager is on its search path; the config folder under the
	// test's own home is not.
	h := here()
	h.folders = h.folders[1:]
	d := Description{Name: name, Argv: []string{activated(t, dir), name}, Log: log, Sockets: []string{sock}}
	p, err := render(h, d)
	if err != nil {
		t.Fatalf("the plan: %v", err)
	}
	d.Sockets = nil
	without, err := render(h, d)
	if err != nil {
		t.Fatalf("the plan with no socket: %v", err)
	}
	t.Cleanup(func() {
		if err := Remove(context.WithoutCancel(t.Context()), p, run); err != nil {
			t.Errorf("the made-up service %s could not be removed after the test: %v", name, err)
		}
	})
	both := func(step, want string) {
		t.Helper()
		var got []string
		for _, unit := range []string{name + ".service", name + ".socket"} {
			out, _, err := run(t.Context(), []string{"systemctl", "--user", "is-enabled", unit}) // it exits 1 for disabled
			if err != nil {
				t.Fatalf("systemctl is-enabled %s: %v", unit, err)
			}
			got = append(got, string(bytes.TrimSpace(out)))
		}
		if !slices.Equal(got, []string{want, want}) {
			t.Errorf("after %s systemd answers %q for the service and its socket unit, want %s for each", step, got, want)
		}
	}

	if err := Enable(t.Context(), p, run); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	both("Enable", "enabled")
	var dial net.Dialer
	if c, err := dial.DialContext(t.Context(), "unix", sock); err == nil {
		got, _ := answerOf(c)
		t.Errorf("after Enable a connection to %s was taken and answered %q; want it refused, as nothing was started", sock, got)
	}
	if err := Start(t.Context(), p, run); err != nil {
		t.Fatalf("Start: %v\n%s", err, logOf(log))
	}
	listening(t, "Start after Enable", sock, name, log)
	if err := Disable(t.Context(), p, run); err != nil {
		t.Fatalf("Disable while it runs: %v", err)
	}
	both("Disable while it runs", "disabled")
	listening(t, "Disable while it runs", sock, name, log)
	if err := Enable(t.Context(), p, run); err != nil {
		t.Fatalf("Enable while it runs: %v", err)
	}
	both("Enable while it runs", "enabled")
	if err := Disable(t.Context(), without, run); err != nil {
		t.Fatalf("Disable by a plan with no socket: %v", err)
	}
	both("Disable by a plan with no socket", "disabled")
	listening(t, "Disable by a plan with no socket", sock, name, log)
}
