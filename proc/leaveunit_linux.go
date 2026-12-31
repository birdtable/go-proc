package proc

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec" //nolint:depguard // proc is the runner: systemd-run is started as an exec.Cmd
	"path/filepath"
	"strconv"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: the shim's report carries an errno, which os does not name
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the start opens its own binary by O_PATH and talks to the shim over a socket pair whose end takes a deadline, which os does not give
)

// errNoLeaveUnit is what Start returns for ErrNoLeaveUnit, as errStale is for ErrStale.
var errNoLeaveUnit = ErrNoLeaveUnit

// The refusals of what a caller asks with LeaveUnit or LeaveUnitBy, given whether systemd runs or not. None
// is ErrNoLeaveUnit: a caller that starts a plain tree on that one is not to do so on its own mistake.
var (
	errLeaveBoth   = fmt.Errorf("%w: Detached.LeaveUnit finds systemd-run itself, and LeaveUnitBy beside it names one", ErrRefused)
	errLeaveParent = fmt.Errorf("%w: Detached.LeaveUnit and LeaveUnitBy are for a tree that outlives this process's unit, and EndWithParent ends it with this process", ErrRefused)
	errLeavePath   = fmt.Errorf("%w: Detached.LeaveUnitBy is not an absolute path, and no name is looked up", ErrRefused)
)

// saidMax is how much of what systemd-run wrote to its stderr a refusal carries, for a person.
const saidMax = 1024

// leaveUnit starts want in a scope of its own, by d.LeaveUnitBy or for d.LeaveUnit by the systemd-run
// of by.leaveBy, and names its tree, with left true; or says by left false, with no error, that want is
// to be started as any other: where neither field is set, or systemd is not this system's init. An init
// that cannot be told is a refusal.
//
// systemd-run --scope asks the user's manager for the scope, is moved into it, and then execs its
// command in the same process, so the pid, its start time, its session and its group are those of the
// process started here, and the tree is named, stopped and reaped as any other. The command is this
// process's own binary, as the shim (leaveShim), which execs want once it has seen that it is in the
// scope and Start has named the tree. A refusal at any step before that ends the whole group, which
// systemd-run or the shim leads, and reaps it, so want has run no instruction.
func leaveUnit(want *process, d Detached, r procRoot, here string, by detachSeams) (tree Tree, left bool, err error) {
	switch {
	case !d.LeaveUnit && d.LeaveUnitBy == "":
		return Tree{}, false, nil
	case d.LeaveUnit && d.LeaveUnitBy != "":
		return Tree{}, false, errLeaveBoth
	case d.EndWithParent:
		return Tree{}, false, errLeaveParent
	case !d.LeaveUnit && !filepath.IsAbs(d.LeaveUnitBy):
		return Tree{}, false, errLeavePath
	}
	if is, err := by.isInit(); err != nil {
		return Tree{}, false, cannotLeave(fmt.Errorf("whether systemd runs this system could not be read: %w", err))
	} else if !is {
		return Tree{}, false, nil
	}
	if err := (Cmd{Path: want.Path, Args: want.Args, Env: want.Env, Dir: want.Dir}).nulRefused(); err != nil {
		return Tree{}, false, err
	}
	if d.LeaveUnit {
		if d.LeaveUnitBy, err = systemdRunOf(by.leaveBy); err != nil {
			return Tree{}, false, cannotLeave(err)
		}
	}
	l, err := newLeaving(want, d)
	if err != nil {
		return Tree{}, false, cannotLeave(err)
	}
	defer l.close()
	held := clonePidfd(l.run, (*os.Process).WithHandle)
	if err := l.run.Start(); err != nil {
		return Tree{}, false, cannotLeave(err)
	}
	fd := held()
	id, err := l.started(r, here, by.bound)
	if err != nil {
		return Tree{}, false, errors.Join(err, by.end.end(l.run, fd, func() error { return nil }))
	}
	given(id)
	return Tree{ID: id, Leader: asLeader(l.run.Process, fd)}, true, nil
}

// systemdRunOf is the first of paths that is a regular file somebody may execute, links followed. PATH
// is not read: a program found there may be anybody's. One that is there and cannot be looked at is an
// error, and no later path is taken in its place.
func systemdRunOf(paths []string) (string, error) {
	for _, path := range paths {
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return path, nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("looking for systemd-run: %w", err)
		}
	}
	return "", fmt.Errorf("no systemd-run that may be executed is at %s: where this system keeps it elsewhere, name it by Detached.LeaveUnitBy", strings.Join(paths, " or "))
}

// cannotLeave is why, as the refusal of a tree that cannot leave its unit.
func cannotLeave(why error) error { return notStarted(fmt.Errorf("%w: %w", errNoLeaveUnit, why)) }

// leaving is one start through systemd-run: want is the program, run the systemd-run that becomes it,
// talk this process's end of the socket pair the shim reports on, said the file systemd-run's stderr
// is, and theirs what this process holds for the child alone, closed once it has started.
type leaving struct {
	want, run  *process
	talk, said *os.File
	theirs     []*os.File
}

// newLeaving readies want's start by d.LeaveUnitBy. Nothing of the caller's is on a command line, in
// the unit's name or in its description, which other users and the journal can read: the program, its
// arguments, its folder and its environment go to the shim in a file in memory. systemd-run has the
// two variables that name the user's manager for its environment and nothing else, so it reads none
// of the program's and expands none in it.
//
// The shim is this process's own binary, opened here and run by that descriptor: the path of the
// binary may hold another version by now, and /proc/self/exe is systemd-run's in the process that execs it.
func newLeaving(want *process, d Detached) (_ *leaving, err error) {
	l := &leaving{want: want}
	defer func() {
		if err != nil {
			l.close()
		}
	}()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("making the shim's socket pair: %w", err)
	}
	unblocked := unix.SetNonblock(pair[0], true) // before NewFile, which gives a deadline to such a one alone
	l.talk = os.NewFile(uintptr(pair[0]), "go-proc-leave")
	l.theirs = []*os.File{os.NewFile(uintptr(pair[1]), "go-proc-leave-shim")}
	if unblocked != nil {
		return nil, fmt.Errorf("making the shim's socket pair: %w", unblocked)
	}
	exe, err := unix.Open("/proc/self/exe", unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("opening this process's own binary: %w", err)
	}
	l.theirs = append(l.theirs, os.NewFile(uintptr(exe), "go-proc-exe"))
	out := d.Output
	if noFile(out) {
		if out, err = os.OpenFile(os.DevNull, os.O_WRONLY, 0); err != nil {
			return nil, fmt.Errorf("opening the null device: %w", err)
		}
		l.theirs = append(l.theirs, out)
	}
	spec, err := memfd()
	if err != nil {
		return nil, fmt.Errorf("making a file in memory: %w", err)
	}
	l.theirs = append(l.theirs, spec)
	if _, err := spec.WriteAt(leaveSpecOf(want), 0); err != nil {
		return nil, fmt.Errorf("writing the program for the shim: %w", err)
	}
	if l.said, err = memfd(); err != nil {
		return nil, fmt.Errorf("making a file in memory: %w", err)
	}
	unit := leaveUnitName()
	l.run = exec.Command(d.LeaveUnitBy, "--user", "--scope", "--quiet", "--collect", "--no-ask-password", //nolint:gosec,noctx // an absolute path the caller names or systemdRunOf found, with arguments of this package's alone; the program outlives every context of this process
		"--unit="+unit, "--description=A program started by go-proc", "--", leaveSelf, leaveMark, unit)
	l.run.Env = []string{}
	for _, name := range [...]string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"} {
		if v, ok := os.LookupEnv(name); ok { //nolint:forbidigo // cli.config.3: the two variables that name the user's manager, read for systemd-run alone, as Bare reads those it gives a child
			l.run.Env = append(l.run.Env, name+"="+v)
		}
	}
	l.run.Stderr = l.said
	// In the order of leaveTalk, leaveExe, leaveOut and leaveSpec, from descriptor 3.
	l.run.ExtraFiles = []*os.File{l.theirs[0], l.theirs[1], out, spec}
	detachFromTerminal(l.run)
	return l, nil
}

// leaveUnitName is a scope's name no other start has: 16 random hex digits in it.
func leaveUnitName() string {
	var b [runBytes]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error: it ends the program when it cannot read
	return "go-proc-tree-" + hex.EncodeToString(b[:]) + ".scope"
}

// leaveSpecOf is want as the shim reads it (leaveSpecIn): its path, its folder, how many arguments it
// has, those, argv[0] first, and its environment as a plain start gives it, each ended by a NUL,
// which none of them holds (nulRefused).
func leaveSpecOf(want *process) []byte {
	var b []byte
	put := func(all ...string) {
		for _, s := range all {
			b = append(append(b, s...), 0)
		}
	}
	put(want.Path, want.Dir, strconv.Itoa(len(want.Args)))
	put(want.Args...)
	put(want.Environ()...)
	return b
}

// started waits until the shim is in its scope and ready to exec the program, bound at most, names
// the tree, and lets the shim go on. The bound is lifted before that, so it ends no program that has
// begun. The shim's exec closes its end of the pair, so an end with nothing more said is a program
// that runs; an exec that failed is the refusal a plain start gives.
func (l *leaving) started(r procRoot, here string, bound time.Duration) (TreeID, error) {
	l.closeTheirs()
	if err := l.talk.SetReadDeadline(time.Now().Add(bound)); err != nil {
		return "", cannotLeave(err)
	}
	if err := l.report(); !errors.Is(err, errLeaveReady) {
		if errors.Is(err, os.ErrDeadlineExceeded) {
			err = fmt.Errorf("%s had the tree in no scope within %s", l.run.Path, bound)
		}
		return "", l.refused(err)
	}
	pid := l.run.Process.Pid
	pgid, born, err := leader(r, pid)
	id, err := named(pid, pgid, born, here, err)
	if err != nil {
		return "", err
	}
	if err := l.talk.SetReadDeadline(time.Time{}); err != nil {
		return "", cannotLeave(err)
	}
	if _, err := l.talk.Write([]byte{shimGo}); err != nil {
		return "", l.refused(err)
	}
	if err := l.report(); !errors.Is(err, io.EOF) {
		return "", l.refused(err)
	}
	return id, nil
}

// errLeaveReady is a shim that is in its scope and waits for the go-ahead.
var errLeaveReady = errors.New("proc: the shim is ready")

// leaveFault is the program's own start, which failed in the shim as err.
type leaveFault struct{ error }

// report is the shim's next report, always an error: errLeaveReady, io.EOF where it said nothing more,
// a leaveFault, or why else it did not go on.
func (l *leaving) report() error {
	var b [2]byte
	if _, err := io.ReadFull(l.talk, b[:]); err != nil {
		return fmt.Errorf("reading the shim's report: %w", err)
	}
	switch errno := syscall.Errno(b[1]); b[0] {
	case leaveReady:
		return errLeaveReady
	case leaveStart:
		return leaveFault{&fs.PathError{Op: "fork/exec", Path: l.want.Path, Err: errno}}
	case leaveElsewhere:
		return errors.New("the process was not in its scope once systemd-run had started it")
	default:
		return fmt.Errorf("the shim could not take a step: %w", errno)
	}
}

// refused is err, a report that is no start, as Start's error: a leaveFault as a plain start's, and
// every other as ErrNoLeaveUnit, with what systemd-run wrote to its stderr, which nothing reads but a
// person.
func (l *leaving) refused(err error) error {
	if fault, ok := errors.AsType[leaveFault](err); ok {
		return notStarted(startFault(l.want, fault.error))
	}
	if errors.Is(err, io.EOF) {
		err = fmt.Errorf("%s ended with the tree in no scope", l.run.Path)
	}
	said := make([]byte, saidMax)
	if n, _ := l.said.ReadAt(said, 0); n > 0 { //nolint:errcheck // a stderr shorter than said ends in io.EOF, and one not read is left out of the words
		err = fmt.Errorf("%w; it wrote %q", err, said[:n])
	}
	return cannotLeave(err)
}

// closeTheirs closes what this process held for the child alone.
func (l *leaving) closeTheirs() {
	for _, f := range l.theirs {
		_ = f.Close() //nolint:errcheck // the child has its own copy, and nothing was written that a close reports
	}
	l.theirs = nil
}

// close closes all l holds.
func (l *leaving) close() {
	l.closeTheirs()
	for _, f := range []*os.File{l.talk, l.said} {
		if f != nil {
			_ = f.Close() //nolint:errcheck // both are this start's own, and nothing is kept in either
		}
	}
}
