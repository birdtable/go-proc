package proc

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: the row hands a shim a socket pair, which os does not make
	"testing"
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the row makes up the kernel's record of a socket's maker, in the type the shim reads it in
)

// leavingBy is Start of d with LeaveUnitBy, or with LeaveUnit and systemd-run looked for at leaveBy, by
// the seams isInit and bound, d.Output a pipe whose read end it gives, and which ends once every process
// that was handed it has.
func leavingBy(t *testing.T, d Detached, isInit func() (bool, error), bound time.Duration, leaveBy ...string) (Tree, *bufio.Reader, error) {
	t.Helper()
	root, err := procOwn(procFS{dir: procMount})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.close() }()
	here, err := place(root)
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	d.Output = w
	cmd := exec.Command(d.Path, d.Args...) //nolint:gosec,noctx // the test binary itself, as a helper
	cmd.Env, cmd.Dir, cmd.Stdout, cmd.Stderr = Bare("GORACE"), d.Dir, w, w
	tree, err := detachWith(cmd, d, root, here, detachSeams{reaper: reaperArgv(), end: endsUnnamed(), isInit: isInit, leaveBy: leaveBy, bound: bound})
	_ = w.Close()
	return tree, bufio.NewReader(r), err
}

// systemdRuns and noSystemd are a system whose init is systemd, and one whose init is not.
func systemdRuns() (bool, error) { return true, nil }
func noSystemd() (bool, error)   { return false, nil }

// systemdStandIn is the path of a script of body, to stand in for systemd-run.
func systemdStandIn(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "systemd-run")
	if err := writeExe(path, []byte("#!/bin/sh\n"+body+"\n")); err != nil {
		t.Fatal(err)
	}
	return path
}

// execsIt is a stand-in's body that execs its command as systemd-run does, in no scope.
const execsIt = `while [ "$1" != -- ]; do shift; done; shift; exec "$@"`

// touchOutOfUnit is a Detached of the touch helper, by the program systemdRun, and the mark it makes.
func touchOutOfUnit(t *testing.T, systemdRun string) (Detached, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(t.TempDir(), "started")
	return Detached{Path: exe, Args: []string{helperMode + "touch", mark}, LeaveUnitBy: systemdRun}, mark
}

// notLeft fails the row unless a start that gave tree and err was refused, with nothing started and
// every process that was handed r's pipe ended.
func notLeft(t *testing.T, name string, tree Tree, r io.Reader, err error, mark string) {
	t.Helper()
	if err == nil || !errors.Is(err, ErrRefused) || errors.Is(err, ErrNotStarted) || tree != (Tree{}) {
		t.Errorf("%s: %v, %v, want no tree and an ErrRefused that is not ErrNotStarted", name, tree, err)
	}
	drained(t, name+": what was started", r)
	if _, err := os.Stat(mark); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: the program ran (%v), want nothing started", name, err)
	}
}

// TestATreeThatCannotLeaveItsUnitIsNotStarted: a Start with LeaveUnitBy is ErrNoLeaveUnit, and its
// program never runs, where systemd-run refuses, as with no user manager to ask; where it runs its
// command in no scope; where its path names no file; and where whether systemd runs the system cannot
// be told. The error of a refusal carries what systemd-run wrote, cut to saidMax bytes.
//
// What it costs when this fails: a caller that asked for a tree its unit's stop does not end is given
// one the stop does end, and learns it when the work is lost.
func TestATreeThatCannotLeaveItsUnitIsNotStarted(t *testing.T) {
	t.Parallel()
	unread := errors.New("unread")
	for _, c := range []struct {
		name, by string
		isInit   func() (bool, error)
		is       error
		says     string
	}{
		{"systemd-run refuses", systemdStandIn(t, `echo "no user manager" >&2; printf '%04000d' 0 | tr 0 x >&2; exit 1`), systemdRuns, ErrNoLeaveUnit, "no user manager"},
		{"systemd-run execs its command in no scope", systemdStandIn(t, execsIt), systemdRuns, ErrNoLeaveUnit, "not in its scope"},
		{"the path names no file", filepath.Join(t.TempDir(), "absent"), systemdRuns, fs.ErrNotExist, "absent"},
		{"the init cannot be told", systemdStandIn(t, execsIt), func() (bool, error) { return false, unread }, unread, "could not be read"},
	} {
		d, mark := touchOutOfUnit(t, c.by)
		tree, r, err := leavingBy(t, d, c.isInit, leaveBound)
		notLeft(t, c.name, tree, r, err, mark)
		if !errors.Is(err, ErrNoLeaveUnit) || !errors.Is(err, c.is) || !strings.Contains(fmt.Sprint(err), c.says) {
			t.Errorf("%s: %v, want ErrNoLeaveUnit and %v, saying %q", c.name, err, c.is, c.says)
		}
		if n := strings.Count(fmt.Sprint(err), "x"); n > saidMax {
			t.Errorf("%s: the error carries %d bytes of a stderr of 4000, want %d at most", c.name, n, saidMax)
		}
	}
}

// TestAStartWhoseScopeNeverComesIsRefusedAtTheBound: a systemd-run that never answers, a child of its
// own beside it, is ended with that child at the bound, and Start is ErrNoLeaveUnit naming the bound.
//
// What it costs when this fails: a user manager that hangs holds the caller's Start for good, or each
// refused start leaves a systemd-run behind that may still start the program.
func TestAStartWhoseScopeNeverComesIsRefusedAtTheBound(t *testing.T) {
	t.Parallel()
	const bound = 500 * time.Millisecond
	// The child outlasts every wait of this row, so one that is left is seen by the pipe it holds. It does
	// not hold the shim's socket, descriptor 3, so a Start with no bound ends with the leader, and is told.
	d, mark := touchOutOfUnit(t, systemdStandIn(t, "sleep 3600 3>&- & sleep 60"))
	tree, r, err := leavingBy(t, d, systemdRuns, bound)
	notLeft(t, "a systemd-run that never answers", tree, r, err, mark)
	if !errors.Is(err, ErrNoLeaveUnit) || !strings.Contains(fmt.Sprint(err), "within "+bound.String()) {
		t.Errorf("a systemd-run that never answers: %v, want ErrNoLeaveUnit at the bound, %v", err, bound)
	}
}

// TestLeaveUnitByRefusesWhatItCannotKeepWhetherSystemdRunsOrNot: LeaveUnitBy beside EndWithParent, and
// one that is not absolute, are refused with ErrRefused and not ErrNoLeaveUnit, and nothing starts, on
// a system systemd runs and on one it does not.
//
// What it costs when this fails: a caller's mistake waits for the first host with systemd to show, or
// a name is looked up in a folder of somebody else's, or a caller that falls back to a plain tree on
// ErrNoLeaveUnit does so for a mistake of its own.
func TestLeaveUnitByRefusesWhatItCannotKeepWhetherSystemdRunsOrNot(t *testing.T) {
	t.Parallel()
	for name, isInit := range map[string]func() (bool, error){"systemd runs": systemdRuns, "systemd does not run": noSystemd} {
		d, mark := touchOutOfUnit(t, systemdStandIn(t, execsIt))
		d.EndWithParent = true
		tree, r, err := leavingBy(t, d, isInit, leaveBound)
		notLeft(t, name+", with EndWithParent", tree, r, err, mark)
		if !errors.Is(err, errLeaveParent) || errors.Is(err, ErrNoLeaveUnit) {
			t.Errorf("%s, with EndWithParent: %v, want %v", name, err, errLeaveParent)
		}
		for _, path := range []string{"systemd-run", "./systemd-run", "bin/systemd-run"} {
			d, mark := touchOutOfUnit(t, path)
			tree, r, err := leavingBy(t, d, isInit, leaveBound)
			notLeft(t, name+", by "+path, tree, r, err, mark)
			if !errors.Is(err, errLeavePath) || errors.Is(err, ErrNoLeaveUnit) {
				t.Errorf("%s, by %q: %v, want %v", name, path, err, errLeavePath)
			}
		}
	}
}

// TestLeaveUnitByChangesNothingWhereSystemdDoesNotRun: where systemd is not the init, a Start with
// LeaveUnitBy starts its tree as one without it, though the path names no file.
//
// What it costs when this fails: a caller that sets the field for every Linux is refused on one with
// another init, where there is no unit to leave.
func TestLeaveUnitByChangesNothingWhereSystemdDoesNotRun(t *testing.T) {
	t.Parallel()
	d, mark := touchOutOfUnit(t, "/absent/systemd-run")
	tree, r, err := leavingBy(t, d, noSystemd, leaveBound)
	if err != nil {
		t.Fatal(err)
	}
	if state, err := tree.Leader.Wait(); err != nil || !state.Success() {
		t.Fatalf("the leader: %v, %v, want it to exit 0", state, err)
	}
	drained(t, "the tree", r)
	if _, err := os.Stat(mark); err != nil {
		t.Errorf("the program made no mark: %v, want it run", err)
	}
}

// touchFound is touchOutOfUnit by LeaveUnit.
func touchFound(t *testing.T) (Detached, string) {
	t.Helper()
	d, mark := touchOutOfUnit(t, "")
	d.LeaveUnit = true
	return d, mark
}

// plantedPath is a PATH whose first folder holds a systemd-run, and the mark that one makes if it is run.
func plantedPath(t *testing.T) (path, ran string) {
	t.Helper()
	ran = filepath.Join(t.TempDir(), "planted")
	planted := systemdStandIn(t, "echo ran > '"+ran+"'; exit 1")
	return filepath.Dir(planted) + string(os.PathListSeparator) + os.Getenv("PATH"), ran
}

// TestLeaveUnitTakesTheFirstSystemdRunOfItsPathsAndNoneOfPATH: Start with LeaveUnit runs the first of
// its paths that is a regular file somebody may execute, a link to one included, and goes on to the next
// where one is not there, is a folder or may not be executed. A systemd-run first on PATH is not run. The
// paths Start gives are /usr/bin/systemd-run and /bin/systemd-run.
//
// What it costs when this fails: a program anybody put in a folder of the caller's PATH is run with the
// caller's rights, or a host that has systemd-run is refused.
func TestLeaveUnitTakesTheFirstSystemdRunOfItsPathsAndNoneOfPATH(t *testing.T) {
	if got, want := detaching().leaveBy, []string{"/usr/bin/systemd-run", "/bin/systemd-run"}; !slices.Equal(got, want) {
		t.Errorf("Start looks for systemd-run at %q, want %q", got, want)
	}
	path, ran := plantedPath(t)
	t.Setenv("PATH", path)
	first := systemdStandIn(t, "echo the first >&2; exit 1")
	second := systemdStandIn(t, "echo the second >&2; exit 1")
	dir := t.TempDir()
	link, plain := filepath.Join(dir, "link"), filepath.Join(dir, "plain")
	if err := errors.Join(os.Symlink(first, link), os.WriteFile(plain, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, at, says string }{
		{"the first is there", first, "the first"},
		{"the first is a link", link, "the first"},
		{"the first is not there", filepath.Join(dir, "absent"), "the second"},
		{"the first is a folder", dir, "the second"},
		{"the first may not be executed", plain, "the second"},
	} {
		d, mark := touchFound(t)
		tree, r, err := leavingBy(t, d, systemdRuns, leaveBound, c.at, second)
		notLeft(t, c.name, tree, r, err, mark)
		if !errors.Is(err, ErrNoLeaveUnit) || !strings.Contains(fmt.Sprint(err), "it wrote \""+c.says) {
			t.Errorf("%s: %v, want the refusal of %s", c.name, err, c.says)
		}
	}
	if _, err := os.Stat(ran); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the systemd-run first on PATH ran (%v), want it not run", err)
	}
}

// TestLeaveUnitWithNoSystemdRunStartsNothing: Start with LeaveUnit is ErrNoLeaveUnit and starts nothing
// where systemd-run is at none of its paths, whether PATH holds one or not, and names those paths and
// LeaveUnitBy; and where a path cannot be looked at, with that error, though the next one is there.
//
// What it costs when this fails: a caller that asked for a tree its unit's stop does not end is given
// one the stop does end, or one started by a program anybody put on its PATH.
func TestLeaveUnitWithNoSystemdRunStartsNothing(t *testing.T) {
	dir := t.TempDir()
	absent := []string{filepath.Join(dir, "a", "systemd-run"), filepath.Join(dir, "b", "systemd-run")}
	there := systemdStandIn(t, "echo the next >&2; exit 1")
	none := func(name string) {
		d, mark := touchFound(t)
		tree, r, err := leavingBy(t, d, systemdRuns, leaveBound, absent...)
		notLeft(t, name, tree, r, err, mark)
		says := fmt.Sprint(err)
		if !errors.Is(err, ErrNoLeaveUnit) || !strings.Contains(says, absent[0]+" or "+absent[1]) || !strings.Contains(says, "Detached.LeaveUnitBy") {
			t.Errorf("%s: %v, want ErrNoLeaveUnit naming %q and LeaveUnitBy", name, err, absent)
		}
	}
	t.Setenv("PATH", dir)
	none("none found, and none on PATH")
	path, ran := plantedPath(t)
	t.Setenv("PATH", path)
	none("none found, and one on PATH")
	if _, err := os.Stat(ran); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the systemd-run on PATH ran (%v), want it not run", err)
	}

	d, mark := touchFound(t)
	tree, r, err := leavingBy(t, d, systemdRuns, leaveBound, filepath.Join(there, "systemd-run"), there)
	notLeft(t, "a path that cannot be looked at", tree, r, err, mark)
	if !errors.Is(err, ErrNoLeaveUnit) || !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("a path that cannot be looked at: %v, want ErrNoLeaveUnit and %v", err, syscall.ENOTDIR)
	}
}

// TestLeaveUnitRefusesWhatItCannotKeepWhetherSystemdRunsOrNot: LeaveUnit beside LeaveUnitBy, absolute or
// not, and beside EndWithParent, is refused with ErrRefused and not ErrNoLeaveUnit, and nothing starts, on
// a system systemd runs and on one it does not.
//
// What it costs when this fails: one of two answers is taken without a word, or a caller's mistake waits
// for the first host with systemd to show.
func TestLeaveUnitRefusesWhatItCannotKeepWhetherSystemdRunsOrNot(t *testing.T) {
	t.Parallel()
	standIn := systemdStandIn(t, execsIt)
	for name, isInit := range map[string]func() (bool, error){"systemd runs": systemdRuns, "systemd does not run": noSystemd} {
		for _, c := range []struct {
			with   string
			by     string
			parent bool
			want   error
		}{
			{"LeaveUnitBy", standIn, false, errLeaveBoth},
			{"a LeaveUnitBy that is not absolute", "systemd-run", false, errLeaveBoth},
			{"EndWithParent", "", true, errLeaveParent},
		} {
			d, mark := touchFound(t)
			d.LeaveUnitBy, d.EndWithParent = c.by, c.parent
			tree, r, err := leavingBy(t, d, isInit, leaveBound, standIn)
			notLeft(t, name+", with "+c.with, tree, r, err, mark)
			if !errors.Is(err, c.want) || errors.Is(err, ErrNoLeaveUnit) {
				t.Errorf("%s, with %s: %v, want %v", name, c.with, err, c.want)
			}
		}
	}
}

// TestLeaveUnitChangesNothingWhereSystemdDoesNotRun: where systemd is not the init, a Start with
// LeaveUnit starts its tree as one without it, and looks for no systemd-run: its one path could not be
// looked at.
//
// What it costs when this fails: a caller that sets the field for every Linux is refused on one with
// another init, where there is no unit to leave.
func TestLeaveUnitChangesNothingWhereSystemdDoesNotRun(t *testing.T) {
	t.Parallel()
	d, mark := touchFound(t)
	tree, r, err := leavingBy(t, d, noSystemd, leaveBound, filepath.Join(systemdStandIn(t, execsIt), "systemd-run"))
	if err != nil {
		t.Fatal(err)
	}
	if state, err := tree.Leader.Wait(); err != nil || !state.Success() {
		t.Fatalf("the leader: %v, %v, want it to exit 0", state, err)
	}
	drained(t, "the tree", r)
	if _, err := os.Stat(mark); err != nil {
		t.Errorf("the program made no mark: %v, want it run", err)
	}
}

// TestTheLeaveShimActsOnlyForItsOwnParent: this binary, started by leaveSelf with the shim's mark and
// a socket pair its own parent made, is the shim, and reports that it is in no scope. Started so by a
// process between them, so that the pair is not its parent's, or with another argv[0], another count
// of arguments or no pair, it exits 127 with nothing said, and none reaches the program's own main.
//
// What it costs when this fails: whoever chooses a program's first argument, by a sudo rule or a
// word handed in from outside, has the program exec what a file it is handed names.
func TestTheLeaveShimActsOnlyForItsOwnParent(t *testing.T) {
	t.Parallel()
	const between = `"$0" "$@"; exit $?`
	for _, c := range []struct {
		name, path string
		args       []string
		paired     bool
		says       string
	}{
		{"its parent's pair", leaveSelf, []string{leaveSelf, leaveMark, "x.scope"}, true, string([]byte{leaveElsewhere, 0})},
		{"a process between", "/bin/sh", []string{"sh", "-c", between, leaveSelf, leaveMark, "x.scope"}, true, ""},
		{"another argv[0]", leaveSelf, []string{"program", leaveMark, "x.scope"}, true, ""},
		{"no scope's name", leaveSelf, []string{leaveSelf, leaveMark}, true, ""},
		{"no pair", leaveSelf, []string{leaveSelf, leaveMark, "x.scope"}, false, ""},
	} {
		said, code := shimmed(t, c.path, c.args, c.paired)
		if said != c.says || code != 127 {
			t.Errorf("%s: it reported %q and exited %d, want %q and 127", c.name, said, code, c.says)
		}
	}
}

// shimmed starts path with args, this binary at descriptor 4 and at 3 one end of a socket pair, or
// where paired is false a file, and gives what it wrote to the pair and its exit code.
func shimmed(t *testing.T, path string, args []string, paired bool) (string, int) {
	t.Helper()
	exe, err := os.Open("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = exe.Close() }()
	syscall.ForkLock.RLock()
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	ours, theirs := os.NewFile(uintptr(pair[0]), "ours"), os.NewFile(uintptr(pair[1]), "theirs")
	defer func() { _ = ours.Close() }()
	talk := theirs
	if !paired {
		talk = exe
	}
	cmd := &process{Path: path, Args: args, Env: Bare("GORACE"), ExtraFiles: []*os.File{talk, exe}}
	err = startTestProcess(cmd)
	_ = theirs.Close()
	if err != nil {
		t.Fatal(err)
	}
	var said []byte
	within(t, "reading what the shim reports", func() { said, err = io.ReadAll(ours) })
	if err != nil {
		t.Errorf("reading what the shim reports: %v", err)
	}
	_ = cmd.Wait() // its exit code is read below
	return string(said), cmd.ProcessState.ExitCode()
}

// TestTheLeaveShimRefusesAStartWithMoreRights: plainExec is true only of an auxiliary vector whose
// AT_SECURE is 0, and false of one that says 1, does not say, or could not be read.
//
// What it costs when this fails: a setuid program that imports proc runs, with its owner's rights,
// what the user who started it names.
func TestTheLeaveShimRefusesAStartWithMoreRights(t *testing.T) {
	t.Parallel()
	const pageSize = 6 // AT_PAGESZ
	for _, c := range []struct {
		name string
		aux  [][2]uintptr
		err  error
		want bool
	}{
		{"0", [][2]uintptr{{pageSize, 4096}, {atSecure, 0}}, nil, true},
		{"1", [][2]uintptr{{pageSize, 4096}, {atSecure, 1}}, nil, false},
		{"not said", [][2]uintptr{{pageSize, 0}}, nil, false},
		{"not read", [][2]uintptr{{atSecure, 0}}, errors.New("unread"), false},
	} {
		if got := plainExec(c.aux, c.err); got != c.want {
			t.Errorf("AT_SECURE %s: %v, want %v", c.name, got, c.want)
		}
	}
}

// TestTheLeaveShimActsOnlyWhereEveryFactIsRight: leaveAllowed is true of the shim as Start starts it,
// and false where one fact alone is another: an argument, AT_SECURE, or the pid, the user or the group
// that made its socket. A maker of pid 0 is no parent, one of pid 0 included.
//
// What it costs when this fails: a program that a launcher starts as another user, with a first
// argument its caller chose, execs with that user's rights what the caller's file names.
func TestTheLeaveShimActsOnlyWhereEveryFactIsRight(t *testing.T) {
	t.Parallel()
	argv, own := []string{leaveSelf, leaveMark, "x.scope"}, unix.Ucred{Pid: 70, Uid: 1000, Gid: 1000}
	plain, secure := [][2]uintptr{{atSecure, 0}}, [][2]uintptr{{atSecure, 1}}
	no := errors.New("no")
	for _, c := range []struct {
		name            string
		argv            []string
		aux             [][2]uintptr
		unread, unasked error
		peer, own       unix.Ucred
		want            bool
	}{
		{"every fact right", argv, plain, nil, nil, own, own, true},
		{"another argv[0]", []string{"program", leaveMark, "x.scope"}, plain, nil, nil, own, own, false},
		{"another count", append(argv[:3:3], "more"), plain, nil, nil, own, own, false},
		{"AT_SECURE 1", argv, secure, nil, nil, own, own, false},
		{"the vector unread", argv, plain, no, nil, own, own, false},
		{"the maker not told", argv, plain, nil, no, own, own, false},
		{"another pid", argv, plain, nil, nil, unix.Ucred{Pid: 71, Uid: 1000, Gid: 1000}, own, false},
		{"another user", argv, plain, nil, nil, unix.Ucred{Pid: 70, Uid: 1001, Gid: 1000}, own, false},
		{"another group", argv, plain, nil, nil, unix.Ucred{Pid: 70, Uid: 1000, Gid: 1001}, own, false},
		{"both pids 0", argv, plain, nil, nil, unix.Ucred{Uid: 1000, Gid: 1000}, unix.Ucred{Uid: 1000, Gid: 1000}, false},
	} {
		if got := leaveAllowed(c.argv, c.aux, c.unread, &c.peer, c.unasked, c.own); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// TestTheLeaveShimReadsWhatStartWroteAndNothingElse: leaveSpecIn gives back the path, the folder, the
// arguments and the environment leaveSpecOf wrote, empty ones among them, and refuses bytes that are
// not that.
//
// What it costs when this fails: an argument is run as the environment, or a cut file as a program.
func TestTheLeaveShimReadsWhatStartWroteAndNothingElse(t *testing.T) {
	t.Parallel()
	want := &process{Path: "/bin/a b", Dir: "", Args: []string{"", "$A", "", "l\n2"}, Env: []string{"A=1", "=nameless", "BAD=\xff", "E="}}
	path, dir, argv, env, ok := leaveSpecIn(leaveSpecOf(want))
	if !ok || path != want.Path || dir != want.Dir || !slices.Equal(argv, want.Args) || !slices.Equal(env, want.Environ()) {
		t.Errorf("read back %q, %q, %q, %q, %v, want %q, %q, %q, %q", path, dir, argv, env, ok, want.Path, want.Dir, want.Args, want.Environ())
	}
	for _, b := range []string{"", "\x00", "/p\x00\x001\x00a", "/p\x00\x000\x00", "/p\x00\x002\x00a\x00", "/p\x00\x00-1\x00a\x00", "/p\x00\x00x\x00a\x00"} {
		if _, _, _, _, ok := leaveSpecIn([]byte(b)); ok {
			t.Errorf("%q was read as a program, want it refused", b)
		}
	}
}

// TestOnlyTheUnitItselfIsTheScope: inScope is true of a process whose cgroup v2 line ends in the
// unit, and false of one in another unit, below the unit, in one whose name ends as the unit's does,
// and of one whose unit only a cgroup v1 line names.
//
// What it costs when this fails: Start says a tree left its unit that is still in it.
func TestOnlyTheUnitItselfIsTheScope(t *testing.T) {
	t.Parallel()
	const unit = "go-proc-tree-0.scope"
	for own, want := range map[string]bool{
		"0::/user.slice/user-1.slice/app.slice/" + unit + "\n":                   true,
		"1:name=systemd:/x\n0::/user.slice/" + unit + "\n":                       true,
		"0::/system.slice/ci.service\n":                                          false,
		"0::/user.slice/" + unit + "/below\n":                                    false,
		"0::/user.slice/x" + unit + "\n":                                         false,
		"1:name=systemd:/user.slice/" + unit + "\n":                              false,
		"1:name=systemd:/user.slice/" + unit + "\n0::/system.slice/ci.service\n": false,
		"": false,
	} {
		if got := inScope([]byte(own), unit); got != want {
			t.Errorf("a process whose cgroup file is %q is in %s: %v, want %v", own, unit, got, want)
		}
	}
}

// leaveUnitTrees is the leave-unit helper: it starts three trees of the hold-while helper on binary,
// "stays" as any other, "leaves" by LeaveUnitBy systemdRun and "finds" by LeaveUnit, their output its
// own, writes the word and the id of each, and holds.
func leaveUnitTrees(systemdRun, binary string) int {
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	for _, c := range []struct {
		word, by string
		find     bool
	}{{"stays", "", false}, {"leaves", systemdRun, false}, {"finds", "", true}} {
		tree, err := Start(Detached{Path: exe, Args: []string{helperMode + "hold-while", binary}, Output: os.Stdout, LeaveUnitBy: c.by, LeaveUnit: c.find}) //nolint:forbidigo // the trees write to the helper's own stdout
		if err != nil {
			return wrote(0, err)
		}
		if code := wrote(os.Stdout.WriteString(c.word + " " + string(tree.ID) + "\nleader-" + c.word + " " + strconv.Itoa(tree.Leader.Pid()) + "\n")); code != 0 { //nolint:forbidigo // a helper's own stdout, which the row reads
			return code
		}
	}
	return then("hold")
}
