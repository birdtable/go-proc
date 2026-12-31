package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec" //nolint:depguard // proc is the runner: Start starts the program its caller names, by a path never looked up, with arguments no shell reads
)

// TreeID names a tree Start or Foreground started, for Stop to end it or Interrupt to ask it to stop, from this
// process or another, as text that passes between them. It names the tree only while the tree's
// leader, the program Start or Foreground started, is not reaped: on Unix the leader's process group, with the
// leader's start time, so a process that later takes the leader's pid is not taken for it; on
// Windows a Job Object named at random, which the leader holds open. On Linux an id is good only on
// the boot, in the pid namespace and in the time namespace that gave it, which it carries: a pid and
// a start time in ticks since boot name a process within those alone, so an id kept across a
// reboot, handed to another pid namespace, or read in another time namespace is ErrStale, and
// nothing is signalled. On Windows an id is good only in the session that gave it, whose namespace
// holds the job's name, and it carries that session: the session's id, a colon, then the job's name.
// Read in another session (a service, a task that runs while its user is logged off, an ssh login)
// it is ErrOtherSession. An id with no session, or whose session is not a session id in decimal,
// with no sign and no leading zero, is refused as one Start does not give.
type TreeID string

// Detached is a program to start detached: in a tree of its own, out of this process's session,
// terminal and console, so it outlives both, and this process too unless EndWithParent is set.
type Detached struct {
	// Path is the program, taken and refused as Cmd's Path is: an absolute path, or a relative one
	// with a separator in it (./tool, bin/tool, ..\tool.exe), resolved against Dir, or against this
	// process's folder when Dir is empty, once, as Start starts it. A bare name is refused, and on
	// Windows a drive with no root after it or a root with no drive before it, and a file that is not
	// a program file, as named or as PATHEXT finds it under Dir (ErrBatch, ErrNotProgram). One that is
	// not there is refused as missing (ErrNotStarted).
	Path string
	// Args are the program's arguments after its name, each passed as one argument; no shell reads
	// them.
	Args []string
	// Dir is the folder the program runs in; empty is this process's.
	Dir string
	// Env is the program's whole environment. nil is Bare(), the safe default; an empty one is none.
	// On Windows the system changes a few names in every program's, over Env's, as Bare says.
	Env []string
	// Output is the file the program's stdout and stderr go to; nil, or a closed file, is the null
	// device, the safe default. The program reads nothing: its stdin is the null device.
	Output *os.File
	// Priority is the priority the program starts at, and every process it starts inherits:
	// PriorityNormal, the zero value, the caller's own, or PriorityReset, the system's ordinary one,
	// as each value says. Any other value is refused, PriorityLow too.
	Priority Priority
	// Breakaway, on Windows, starts the tree out of every Job Object the caller is in, so no end of
	// those jobs ends it. The zero value, false, nests the tree's job in the caller's, and a caller's
	// job that ends its processes ends the tree too. From a caller in no job the two are the same.
	//
	// It is whole or it is nothing: where any job the caller is in does not allow breakaway, its own
	// or one outside that, Start starts nothing and the error matches ErrNoBreakaway, and a caller
	// that takes the nested tree instead asks again without it. Of go-proc's own jobs, a run's allows
	// it with Cmd.AllowBreakaway, which is refused beside any Limits, a Start tree's with its
	// AllowBreakaway, and a Foreground's with Fore.AllowBreakaway; a JoinTree's never does. A job that
	// does not allow it is a refusal even where it would never have ended the tree, since Start cannot
	// read an outer job's limits.
	// A Foreground's end still ends a tree that left while the process that started it runs in the
	// Foreground's, as read then, so a tree meant to outlive one is started by a program that then exits.
	// A tree that leaves keeps the priority it inherited, a PriorityLow run's included, unless
	// Priority is PriorityReset.
	//
	// On every other system it changes nothing: Run's kill reaches each process descended from its
	// program, across sessions, as read when it fires, so a tree started inside a run is not promised
	// to outlive that run. What leaves this process's systemd unit on Linux is LeaveUnit.
	Breakaway bool
	// AllowBreakaway, on Windows, lets a process of this tree leave it by asking to, as a Start with
	// Breakaway from inside it does. The zero value, false, lets none leave, so Stop reaches the whole
	// tree. Breakaway is this tree leaving its caller; AllowBreakaway is others leaving this tree.
	//
	// It costs the tree its hold on every such process: any program of the tree may ask, by
	// CREATE_BREAKAWAY_FROM_JOB, not only one go-proc starts, and Stop and Interrupt do not reach one
	// that left, nor do Usage and Pids count it. EndTreeID also ends each process descended from one
	// in the tree's job, as read then, so it still ends one that left while its parent runs there, and
	// does not reach it once that parent has exited, nor one that leaves after that read. A process that
	// does not ask stays in the tree. The leader may ask from its first instruction, so one that asked and
	// left before Start returned is not ended, as the rest of the tree is, if this process dies in that
	// moment, or if Start cannot lift the job that ends the tree with this process and returns an error.
	//
	// On every other system it changes nothing.
	AllowBreakaway bool
	// EndWithParent ends the tree when this process, the one that called Start, dies, by any end,
	// SIGKILL and TerminateProcess included, which no deferred call or handler of this process sees.
	// The zero value, false, leaves the tree running past this process.
	//
	// It holds until Leader.Wait has reaped the leader. That reap lets the tree go and ends nothing: a
	// process the leader left behind runs on, and outlives this process, as without it. Nothing else
	// lets go: a Leader that is released, or dropped and collected, leaves the tree held to this
	// process's end, and what holds it with it. Stop, Interrupt, Usage, Pids and EndTreeID act on the
	// tree as without it, from this process or another. With Breakaway the tree leaves this process's
	// jobs and still ends with this process; with AllowBreakaway a process that left it is not held.
	//
	// On Linux and macOS a reaper holds it, as Cmd.EndWithParent's does: /bin/sh, here in a session of
	// its own, in / with no environment, started before the leader and reading a pipe whose one write
	// end this process holds, close on exec. When this process dies the kernel closes that end, and
	// the reaper kills the leader's process group by SIGKILL, on macOS again while it is there, within
	// the bound Cmd.EndWithParent gives. An exec closes that end too, so a process that replaces itself
	// by exec ends the tree, though its pid lives on. A reaper that cannot start refuses the Start, one
	// that ended before it was handed the group fails it, and neither leaves a tree. One that died
	// later is named in Leader.Wait's error, beside the leader's state. After Leader.Release a leader
	// that has exited stays a zombie until this process ends, as without the field. On Windows this
	// process holds a Job Object that ends the tree when its last handle closes, as the kernel closes
	// it at this process's death.
	//
	// What it does not reach: on Linux and macOS, a process that left the leader's group, by setsid or
	// setpgid, and one the reaper may not signal, as a program that changed its user; on macOS, one that
	// escaped every kill within that bound, which nobody is told of. At the user's process limit the
	// reaper on macOS may end sooner, and so may leave a process. Each Run makes a group of its own, so
	// a program the tree starts by Run is not reached, unless that run sets Cmd.EndWithParent too, nor
	// is a tree it starts by Start. Nor does it reach the tree where this process dies in the moment
	// between the leader's start and the reaper's reading of its group. A leader reaped by no Wait of
	// its Leader, as a wait-any loop of this process or an ignored SIGCHLD reaps it, leaves the reaper
	// holding its group's id, which a new group may take once no process of the old one is left. Where
	// that may happen, keep the Leader and call Wait, which lets go: after Leader.Release, or once the
	// Leader is dropped, nothing lets the reaper go, and when this process dies it kills whichever
	// group has the id by then.
	//
	// On every other system Start with it is refused, with an error that wraps ErrRefused and
	// ErrNotHeld, and nothing starts.
	EndWithParent bool
	// LeaveUnit, on Linux, starts the tree in a scope of its own under the user's systemd manager, so
	// stopping the unit this process is in does not end it. False, the zero value, leaves the tree in
	// this process's unit.
	//
	// The scope is had through systemd-run, which Start finds itself: /usr/bin/systemd-run, then
	// /bin/systemd-run, the first that is a regular file somebody may execute, links followed. It looks
	// nowhere else, and neither PATH nor any other variable changes that. A system that keeps it
	// elsewhere, as NixOS does, needs LeaveUnitBy.
	//
	// It is whole or it is nothing: Start returns once the program is in its scope, or starts nothing
	// and the error matches ErrNoLeaveUnit, as where systemd-run is at neither path, no manager answers,
	// or the scope is not there within 30 seconds. A caller that takes a tree in its own unit instead
	// asks again without it. A program that could not be started is refused as without it
	// (ErrNotStarted), and leaves no scope. EndWithParent beside it, and LeaveUnitBy beside it, are
	// refused on Linux whether systemd runs there or not, with an error that matches ErrRefused and not
	// ErrNoLeaveUnit.
	//
	// The manager is reached by this process's XDG_RUNTIME_DIR and DBUS_SESSION_BUS_ADDRESS, neither of
	// which the program is given: its environment is Env, as without it. No other user reads the
	// program's path or arguments in the scope's name or description, or on systemd-run's command line.
	// The program is started through this process's own binary, as it was when this process started, so
	// a caller whose binary is setuid or has file capabilities is refused, and so is one on a system
	// with cgroup v1 alone.
	//
	// The scope does not outlive the user's manager, which ends after the user's last logout where
	// lingering is off (loginctl enable-linger). A tree that leaves the unit also leaves the cgroup of
	// any run it was started in, so that run's Limits no longer hold it. Stop, Interrupt and Leader act
	// on the tree as without it.
	//
	// Where systemd is not the system's init, and on every other system, it changes nothing, and
	// nothing is looked for.
	LeaveUnit bool
	// LeaveUnitBy, on Linux, is LeaveUnit by the systemd-run at this absolute path, for a system that
	// keeps it in neither folder LeaveUnit looks in. Empty, the zero value, names none. What LeaveUnit
	// says of the tree, of the refusals and of other systems holds for it too. A path that names no file
	// is ErrNoLeaveUnit, and one that is not absolute is refused as EndWithParent beside it is.
	LeaveUnitBy string
}

// Tree is a tree Start started.
type Tree struct {
	// ID names the tree to Stop.
	ID TreeID
	// Leader is the program Start started. Its Wait reaps it, and ID names nothing from then on. A
	// caller that exits without the wait leaves the reap to the system.
	Leader *Leader
}

// ErrStale is a Stop or an Interrupt of a tree whose leader is gone, or was reaped: nothing was
// signalled, since the id may name a process that took the leader's pid. On Windows a process of
// the caller's user, in the tree or not, that duplicates the job's handle, marks it inheritable or
// opens the job by name keeps the id live past the leader's reap, so a Stop ends what is left of
// that tree and returns nil.
var ErrStale = errors.New("proc: the tree id names no live tree, since its leader is gone or reaped, and nothing was signalled")

// errStale is what each gate returns for ErrStale: the value ErrStale was given here, so a value a
// caller or a dependency stores in ErrStale later, nil included, changes what a match finds and never
// lets Stop signal.
var errStale = ErrStale

// ErrOtherSession is a Stop, an Interrupt, a Usage or a Pids on Windows of an id another session gave
// than the caller's: the tree's job is named in that session's namespace, which the caller does not
// read. The error names both sessions, and errors.Is finds ErrStale in it too, so a caller that
// handles ErrStale handles it. No job is opened and nothing is signalled, and the tree runs on. On
// every other system no call returns it.
var ErrOtherSession = errors.New("proc: the tree id is of another session than this process's, and nothing was signalled")

// ErrNoBreakaway is a Start with Detached.Breakaway on Windows from a caller in a Job Object that
// lets no process leave it: nothing was started. The error says whether that job is the caller's own
// or one outside it. On every other system no call returns it.
var ErrNoBreakaway = errors.New("proc: a job the caller is in allows no breakaway, so the tree cannot leave it and was not started")

// ErrNoLeaveUnit is a Start with Detached.LeaveUnit or LeaveUnitBy on Linux whose tree could not be put
// in a scope of its own: nothing was started. The error says why, for a person to read: with the paths
// looked at where no systemd-run was found, and else with what it wrote to its stderr, cut to 1 KiB. It
// wraps ErrRefused too. On every other system no call returns it.
var ErrNoLeaveUnit = errors.New("proc: the tree cannot leave the systemd unit the caller is in and was not started")

// errNoTreeID is Start, Stop and Interrupt on a Unix with no way here to read a process's start time:
// without it a process that took a reaped leader's pid would be taken for the leader, and its group
// killed.
var errNoTreeID = fmt.Errorf("proc: this system gives no way here to tell a tree's leader from a process that took its pid later, so it starts no detached tree and stops none by id: %w", errors.ErrUnsupported)

// treeIDKind is how a system names a tree for Stop.
type treeIDKind int

const (
	// idNone is a system with no tree.
	idNone treeIDKind = iota
	// idUnread is a Unix whose process table is not read here for a start time.
	idUnread
	// idGroup is a Unix that names a tree by its process group and its leader's start time.
	idGroup
	// idJob is Windows, which names a tree by its Job Object's name.
	idJob
)

// unnamed is why a system of kind k starts no detached tree and stops none by id, or nil.
func unnamed(k treeIDKind) error {
	switch k {
	case idNone:
		return errNoTree
	case idUnread:
		return errNoTreeID
	case idGroup, idJob:
	}
	return nil
}

// errTreeID is a Stop of an id that is not one Start gives on this system.
var errTreeID = errors.New("proc: the tree id is not one Start gives on this system, and nothing was signalled")

// Start starts d's program detached and returns its tree. On Unix the program leads a session of
// its own, so the hangup a terminal sends when it closes does not reach it; on Windows it has no
// console, so none opens, and is in a Job Object of its own. On Windows a caller that is in a job
// starts the tree in it, unless Detached.Breakaway asks for one that leaves: the tree's job is
// nested in the caller's, and a caller's job that ends its processes ends the tree too. A Breakaway
// start from a caller in a job makes one more process, sort.exe of the system's folder, for a
// moment, to learn whether an outer job kept the leader, which is still suspended then; Start ends
// it before it returns, and a caller killed in that moment leaves it to end by itself, at once. On
// Windows a console program the tree starts opens a console, and its window, unless it is started
// with CREATE_NO_WINDOW or DETACHED_PROCESS. On Windows the leader is made in its tree's job, and
// in a job that ends it if the caller dies before the tree is whole, before its first instruction,
// so a caller killed while Start runs leaves no process; a Windows older than Windows 10 and
// Windows Server 2016, which cannot make a process in a job, starts nothing, and the error wraps
// ErrNotHeld. Every process the program starts is in its tree unless it leaves, as on Unix a new
// session does, and on Windows one that asks to, where AllowBreakaway is set. A d refused as Run
// refuses a Cmd's Path starts nothing, and so does a system with no tree to name, and on Linux a
// /proc that is not the root of a proc file system or not this pid namespace's own: the error then
// wraps errors.ErrUnsupported. A program that could not be started, as a Path that names no file, is
// refused as Run refuses it: the error wraps ErrRefused, with the system's own inside, and
// ErrNotStarted where the cause is the program's own, and there is no tree. On Linux a failed close of the descriptor that check opened is an
// error returned with the tree, which runs: a caller that has an error and a Tree with an ID stops
// the tree by it, which no later call can name again. On Unix a program that has started and whose
// tree cannot be named is killed, with its group, and the error returned; but where this process
// ignores SIGCHLD and the program has exited by then, the system has reaped it and its pid may be
// another's, so nothing is signalled by that number, and what the program had started runs on.
// On macOS that kill, and so Start, may take 5 seconds or more, where the group is slow to die.
// On Linux a tree outlives the systemd unit this process is in only with Detached.LeaveUnit or
// LeaveUnitBy.
// Interrupt asks a started tree to stop, and Stop kills it.
func Start(d Detached) (Tree, error) {
	return start(d, procFS{dir: procMount})
}

// procMount is the proc mount the Linux guard reads, which Start and Stop first open and check is the
// root of a proc file system and this pid namespace's own (procOwn); no other system reads one.
const procMount = "/proc"

// procFS is the proc mount start and stop read: dir, procMount but in a test of the package. standIn
// takes dir for the root of a proc file system, so a folder of planted files stands in for one past
// that check, and noOpenat2 takes the kernel for one with no openat2. Each is read in procOwn alone,
// and only a test sets it (TestNoProgramThatImportsProcLinksTesting).
type procFS struct {
	dir       string
	standIn   bool
	noOpenat2 bool
}

// start is Start, with proc the mount procOwn checks; a test of the package gives a stand-in. A
// failed close of the mount's descriptor is an error with the tree, which then runs.
func start(d Detached, proc procFS) (tree Tree, err error) {
	// Before the tree's id is asked for, so a system with neither says which field it refuses.
	if err := parentRefused(d.EndWithParent, parentHeld); err != nil {
		return Tree{}, err
	}
	if err := unnamed(treeIDHere); err != nil {
		return Tree{}, err
	}
	root, err := procOwn(proc)
	if err != nil {
		return Tree{}, notStarted(err)
	}
	defer func() { err = errors.Join(err, root.close()) }()
	here, err := place(root)
	if err != nil {
		return Tree{}, notStarted(err)
	}
	if d.Priority != PriorityNormal && d.Priority != PriorityReset {
		return Tree{}, errDetachedPriority
	}
	if err := pathRefused(d.Path); err != nil {
		return Tree{}, err
	}
	if programsOnly {
		if err := unstartable(d.Path, d.Dir); err != nil {
			return Tree{}, err
		}
	}
	env := d.Env
	if env == nil {
		env = Bare()
	}
	cmd := exec.Command(d.Path, d.Args...) //nolint:gosec,noctx // a path the caller names, absolute or resolved against Dir, never a name looked up, with arguments no shell reads, on Windows a program file alone (programsOnly); the program outlives every context of this process
	cmd.Dir, cmd.Env = d.Dir, append([]string{}, env...)
	// A nil *os.File in the io.Writer fields would not be nil there, and a closed one is no file.
	if !noFile(d.Output) {
		cmd.Stdout, cmd.Stderr = d.Output, d.Output
	}
	return detach(cmd, d, root, here)
}

// Stop kills every process of the tree id names, at once: on Unix by SIGKILL to its process group,
// only while its leader is the process Start or Foreground started and not yet reaped, the guard Run's kill keeps;
// on Windows by ending its Job Object, which a process that left the tree, as Detached.AllowBreakaway
// lets it, is not in. An id whose leader is gone is ErrStale, and one Start does not
// give here is refused; neither signals anything. On Linux so is a /proc that is a link, is not the
// root of a proc file system, or is not this pid namespace's own, before any file below it is read as
// a process's, with an error that wraps errors.ErrUnsupported; every read after goes below the one
// descriptor that check opened, across no mount where the kernel gives openat2, and what that leaves
// open is in procOwn's doc and docs/proc.md. On Windows an id another session gave is
// ErrOtherSession. On Unix a group that
// answers the kill with EPERM is an error wrapping syscall.EPERM, never os.ErrProcessDone: the tree may run on. On macOS the group is
// stopped by SIGSTOP, with the same guard, before its kill, so a process the tree forks as the kill
// lands is not missed by it; a process of the tree sees a SIGSTOP before its SIGKILL,
// one mid-exec at each of Stop's listings is in none and may run on, with no error,
// and a group that answers that first SIGSTOP with EPERM is the same error. Stop sends no SIGCONT:
// a tree is left stopped if the caller dies between the two, and a second Stop of the id kills it.
// On a system with no tree to name the error wraps errors.ErrUnsupported.
// Stop asks nothing first: Interrupt asks the tree to stop, with a signal its programs can catch.
//
// Stop waits for no process to exit, but on macOS, where it kills until no live process of the group
// answers: on Windows and Linux it returns once the kill is sent, and a process of the tree may run
// for a moment more. Leader.Wait waits for the tree's leader, and for that process alone.
//
// An id is a name, not a capability: on Unix anyone may build one for a session leader from its pid
// and start time, which the system shows, so holding one proves nothing. What holds is the kill's own
// permission check, which an id does not widen. On Windows an id is a session's number and a job's
// name, which any process of the caller's user in that session may read from the session's object
// directory, so holding one proves nothing there either. What holds is the job's own access check,
// which an id does not widen.
func Stop(id TreeID) error {
	return stop(id, procFS{dir: procMount}, ender())
}

// stop is Stop, with proc the mount procOwn checks and k the killer; a test of the package gives
// stand-ins.
func stop(id TreeID, proc procFS, k killer) error { return onTree(id, proc, k, stopAt) }

// Interrupt asks the tree id names to stop, with a signal its programs can catch, and returns
// once the signal is sent; it does not wait and it kills nothing. On Linux and macOS it sends the
// tree's process group one SIGINT, after Stop's checks, in Stop's order and under Stop's guard: an
// id Start does not give here is refused as Stop refuses it, and one whose leader is gone or
// reaped is ErrStale, neither signalling anything; a group that answers the signal as gone is
// ErrStale too, and one that answers EPERM is an error wrapping syscall.EPERM. No signal follows
// the first, and no SIGSTOP goes before it. A program that ignores SIGINT, or was started with it
// ignored, runs on: the wait, how long it lasts and the Stop after it are the caller's. On Windows
// nothing is sent and the tree runs on, with an error wrapping errors.ErrUnsupported: Start gives a
// tree no console (DETACHED_PROCESS), and Windows delivers CTRL_BREAK_EVENT only to processes that
// share the sender's console. Foreground's tree, which shares its caller's console, is refused so too. The id is checked and its job opened first, so an id Start does not
// give and a stale one read there as they do to Stop. On a system with no tree to name the error
// is Stop's. As with Stop, an id is a name, not a capability, and the signal's own permission
// check is what holds.
func Interrupt(id TreeID) error {
	return interrupt(id, procFS{dir: procMount}, ender())
}

// interrupt is Interrupt, with proc and k as stop takes them.
func interrupt(id TreeID, proc procFS, k killer) error { return onTree(id, proc, k, interruptAt) }

// onTree is what Stop and Interrupt do before either acts, the same for both: a system that names no
// tree refuses, then the proc mount is opened and checked (procOwn) and where an id is good read
// from it (place). act, stopAt or interruptAt, then acts on id by k, reading below that one mount.
func onTree(id TreeID, proc procFS, k killer, act func(TreeID, procRoot, string, killer) error) (err error) {
	if err := unnamed(treeIDHere); err != nil {
		return err
	}
	root, err := procOwn(proc)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.close()) }()
	here, err := place(root)
	if err != nil {
		return err
	}
	return act(id, root, here, k)
}
