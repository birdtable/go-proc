//go:build linux && live

package proc

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// systemdRunPath is where the rows' systems keep systemd-run.
const systemdRunPath = "/usr/bin/systemd-run"

// runtimeDir is the folder a login gives XDG_RUNTIME_DIR, by which a user's systemd manager is reached.
func runtimeDir() string {
	return "/run/user/" + strconv.Itoa(os.Getuid()) //nolint:forbidigo // systemd names the folder by the uid
}

// managed fails the row where XDG_RUNTIME_DIR, as the row set it, leads to no user manager.
func managed(t *testing.T) {
	t.Helper()
	if out, err := exec.Command("systemctl", "--user", "show-environment").CombinedOutput(); err != nil { //nolint:noctx // it answers at once
		t.Fatalf("this system has no user manager to reach (%v): %s", err, out)
	}
}

// noScopeLeft waits until the user's manager has no scope of Start's.
func noScopeLeft(t *testing.T) {
	t.Helper()
	within(t, "waiting until no scope of Start's is left", func() {
		for {
			out, err := exec.Command("systemctl", "--user", "list-units", "--all", "--plain", "--no-legend", "go-proc-tree-*").CombinedOutput() //nolint:noctx // it answers at once
			if err != nil {
				t.Errorf("listing the scopes: %v: %s", err, out)
			}
			if err != nil || len(out) == 0 {
				return
			}
		}
	})
}

// TestATreeThatLeavesItsUnitOutlivesItsStop: a user unit's program starts three trees, one with
// LeaveUnitBy and one with LeaveUnit, which finds this system's systemd-run itself, and the unit is
// stopped. The tree with neither field ends with the unit; the other two run on, and the id Start gave
// names each still, by which Stop ends it.
//
// What it costs when this fails: a service that is restarted takes with it the work it started to
// outlive it.
func TestATreeThatLeavesItsUnitOutlivesItsStop(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir())
	managed(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	unit := "go-proc-row-" + strconv.Itoa(os.Getpid()) + ".service"
	run := exec.Command(systemdRunPath, "--user", "--quiet", "--collect", "--pipe", "--unit="+unit, "--setenv=GORACE="+os.Getenv("GORACE"), //nolint:gosec,noctx // systemd-run on this test binary; the row stops the unit
		"--setenv=XDG_RUNTIME_DIR="+os.Getenv("XDG_RUNTIME_DIR"), exe, helperMode+"leave-unit", systemdRunPath, strconv.Itoa(os.Getpid()))
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	run.Stdout, run.Stderr = w, w
	err = run.Start()
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	out := bufio.NewReader(r)
	got := lines(t, out, 6)
	t.Cleanup(func() { _, _ = Stop(TreeID(got["leaves"])), Stop(TreeID(got["finds"])) }) // stale once stopped below
	pids := map[string]treePid{}
	for _, word := range []string{"stays", "leaves", "finds"} {
		pid, err := strconv.Atoi(got["leader-"+word])
		if err != nil {
			t.Fatalf("the unit's program wrote %q", got)
		}
		born, err := StartOf(pid)
		if err != nil {
			t.Fatalf("the leader of the tree that %s: %v", word, err)
		}
		pids[word] = treePid{"leader of the tree that " + word, pid, born}
	}

	if out, err := exec.Command("systemctl", "--user", "stop", unit).CombinedOutput(); err != nil { //nolint:gosec,noctx // the unit is the row's own, and it returns once that has stopped
		t.Fatalf("stopping the unit: %v: %s", err, out)
	}
	_ = run.Wait() // systemd-run's own exit code is the unit's, which was stopped
	goneBy(t, pids["stays"])
	for _, word := range []string{"leaves", "finds"} {
		if err := Stop(TreeID(got[word])); err != nil {
			t.Errorf("Stop(%q) of the tree that %s once the unit had stopped: %v, want the tree there and killed", got[word], word, err)
		}
		goneBy(t, pids[word])
	}
	drained(t, "the three trees, once ended", out)
	noScopeLeft(t)
}

// seen is what a running process shows of what it was started with: its arguments, its environment and
// its folder, and each descriptor it has open with what it is.
type seen struct{ argv, env, dir, open string }

// see reads what the process pid shows.
func see(t *testing.T, pid int) seen {
	t.Helper()
	at := filepath.Join("/proc", strconv.Itoa(pid))
	argv, errA := os.ReadFile(filepath.Join(at, "cmdline"))
	env, errE := os.ReadFile(filepath.Join(at, "environ"))
	dir, errD := os.Readlink(filepath.Join(at, "cwd"))
	fds, errF := os.ReadDir(filepath.Join(at, "fd"))
	if err := errors.Join(errA, errE, errD, errF); err != nil {
		t.Fatal(err)
	}
	var open []string
	for _, fd := range fds {
		to, err := os.Readlink(filepath.Join(at, "fd", fd.Name()))
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, fd.Name()+" "+to)
	}
	slices.Sort(open)
	return seen{string(argv), string(env), dir, strings.Join(open, "\n")}
}

// TestATreeThatLeavesItsUnitIsStartedAsAnyOther: a tree with LeaveUnitBy is in a scope of its own once
// Start returns, and its program's arguments, environment, folder and open descriptors are, to the
// byte, those of the same tree without the field: "$A" and "%n" stay as given, INVOCATION_ID is the
// caller's, and no XDG_RUNTIME_DIR is added. Stop ends it, its Leader is this process's child, and no
// scope is left. The program is a shell, which opens no file of its own, so each descriptor it shows
// was handed to it: Go's runtime opens cpu.max where its cgroup has one.
//
// What it costs when this fails: a program is handed another argument than its caller gave, or a
// variable or an open file of the start's own; or Start says a tree left its unit before it has.
func TestATreeThatLeavesItsUnitIsStartedAsAnyOther(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir())
	managed(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	d := Detached{
		Path: "/bin/sh", Args: []string{"-c", "sleep 3600 & echo $$; wait", "$A", "${A}", "%n", "", "a b"}, Dir: t.TempDir(), Output: w,
		Env: append(Bare(), "A=1", "INVOCATION_ID=the caller's", "odd.name=x", "BAD=\xff", "=nameless"),
	}
	out := bufio.NewReader(r)
	var shown []seen
	for _, by := range []string{"", systemdRunPath} {
		d.LeaveUnitBy = by
		tree, err := Start(d)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = Stop(tree.ID) }) // stale once stopped below
		own, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(tree.Leader.Pid()), "cgroup"))
		if in := regexp.MustCompile(`/go-proc-tree-[0-9a-f]{16}\.scope\n$`).Match(own); err != nil || in != (by != "") {
			t.Errorf("by %q the leader's cgroup is %q (%v) as Start returns, want it in a scope: %v", by, own, err, by != "")
		}
		within(t, "reading the program's pid", func() {
			if line, err := out.ReadString('\n'); line != strconv.Itoa(tree.Leader.Pid())+"\n" {
				t.Errorf("by %q the program wrote %q (%v), want its leader's pid, %d", by, line, err, tree.Leader.Pid())
			}
		})
		shown = append(shown, see(t, tree.Leader.Pid()))
		if err := Stop(tree.ID); err != nil {
			t.Errorf("Stop(%q): %v", tree.ID, err)
		}
		killedBy(t, tree)
	}
	if shown[0] != shown[1] {
		t.Errorf("the program shows\n%+q\nwith LeaveUnitBy, want\n%+q\nas without it", shown[1], shown[0])
	}
	_ = w.Close()
	drained(t, "both trees, once stopped", out)
	noScopeLeft(t)
}

// TestAProgramThatIsMissingIsToldAsWithoutLeaveUnitBy: with LeaveUnitBy a Path that names no file, one
// that may not be executed, and a Dir that is not there are each ErrNotStarted with the system's error,
// and not ErrNoLeaveUnit, and no scope is left; and with no manager to reach, the real systemd-run's
// refusal is ErrNoLeaveUnit.
//
// What it costs when this fails: a caller told that its program is missing where it cannot leave the
// unit, or the other way round, mends the wrong one.
func TestAProgramThatIsMissingIsToldAsWithoutLeaveUnitBy(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir())
	managed(t)
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		d    Detached
		want error
	}{
		{"no file", Detached{Path: filepath.Join(dir, "absent")}, fs.ErrNotExist},
		{"no right to execute", Detached{Path: plain}, fs.ErrPermission},
		{"no folder", Detached{Path: "/bin/sh", Dir: filepath.Join(dir, "absent")}, fs.ErrNotExist},
	} {
		c.d.LeaveUnitBy = systemdRunPath
		tree, err := Start(c.d)
		if !errors.Is(err, ErrNotStarted) || !errors.Is(err, c.want) || errors.Is(err, ErrNoLeaveUnit) || tree != (Tree{}) {
			t.Errorf("%s: %v, %v, want no tree and ErrNotStarted with %v", c.name, tree, err, c.want)
		}
	}
	noScopeLeft(t)

	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(dir, "absent"))
	d, mark := touchOutOfUnit(t, systemdRunPath)
	if tree, err := Start(d); !errors.Is(err, ErrNoLeaveUnit) || errors.Is(err, ErrNotStarted) || tree != (Tree{}) {
		t.Errorf("with no manager to reach: %v, %v, want no tree and ErrNoLeaveUnit", tree, err)
	}
	if _, err := os.Stat(mark); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("with no manager to reach the program ran (%v), want nothing started", err)
	}
}
