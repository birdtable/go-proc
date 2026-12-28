package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec" //nolint:depguard // proc is the runner: Foreground starts the program its caller names, by a path never looked up, with arguments no shell reads
	"slices"
	"strings"
	"time"
)

// Fore is a program to run in this process's foreground: in a tree of its own, on Unix a process
// group in this process's session and on Windows a Job Object that shares this process's console,
// with this process's own stdin, stdout and stderr handed on as they are, with no pipe and no cap,
// and no deadline but its context's.
type Fore struct {
	// Path, Args, Dir and Env are taken as Detached's are: Path is never looked up, and a nil Env is
	// Bare().
	Path string
	Args []string
	Dir  string
	Env  []string
	// Started, where set, is called once, as soon as the program runs, with its tree's id, which Stop,
	// Interrupt and EndTreeID take from any process. Its error is returned with the run's, which goes
	// on. Until it returns no Forward signal is passed on and the context's end waits, so it is kept short.
	// Where the context ended before macOS's shim said the program starts (Priority), it is not called.
	Started func(TreeID) error
	// Forward is the signals this process passes on until Foreground returns (Unix), and does not act
	// on itself until then: to the tree's process group while the program runs, and during the Left
	// wait to every process the tree still holds. nil is StopContext's SIGINT, SIGTERM and
	// SIGHUP, and SIGQUIT, less each this process ignores when Foreground is called, as under nohup, which stays
	// ignored for it and for the tree; a listed set is taken as given, and an empty, non-nil one is
	// none, as exec.Cmd.Env tells nil from empty. The tree's group is
	// not the terminal's foreground group, so the terminal's Ctrl+C (SIGINT), Ctrl+\ (SIGQUIT) and
	// hangup (SIGHUP) reach this process alone, and reach the tree by Forward: a Forward without them
	// leaves the tree running, unended, with no one holding its id, when one of them ends this process.
	// SIGKILL and SIGSTOP, which no process catches, are refused. On Windows a nil or empty Forward
	// sends nothing, as the console sends Ctrl+C to every process attached to it, and any other is
	// refused.
	Forward []os.Signal
	// Left is how long a tree that still holds processes once the program has exited is given to end
	// them: they are sent one SIGTERM, waited for up to Left, and what is left is ended (EndTreeID's
	// end). Zero is DefaultLeft; below zero ends them at once, with no SIGTERM, as Run does. Windows,
	// where nothing a program can catch is sent, waits so with no SIGTERM.
	Left time.Duration
	// Grace is what the context's end gives the tree: one SIGTERM, then the tree ended Grace later or
	// once it has exited; zero ends it at once. Windows refuses a Grace above zero.
	Grace time.Duration
	// Priority is the scheduling priority the program starts at, which every process it starts
	// inherits, as Cmd.Priority's: each system starts it the same way, on macOS through the same
	// shim, with its contract and cost, and refuses it alike.
	Priority Priority
	// AllowBreakaway, on Windows, lets a process of the run leave the tree's Job Object by asking to, as
	// a Start with Detached.Breakaway from inside it does. The zero value, false, lets none leave.
	//
	// It costs the run its hold on every such process: any program of the tree may ask, by
	// CREATE_BREAKAWAY_FROM_JOB, not only one go-proc starts. Foreground ends its tree as without it, as
	// EndTreeID does, so it still ends one that left while its parent runs in the tree, as the tree is read
	// when the run ends: one that leaves between that read and its parent's end runs on. Once that parent
	// no longer runs there, what left outlives the run: its context's end, the Left wait and this process;
	// ForeResult.Left does not tell of it, nor do Stop, Usage and Pids of the tree's id reach it. A process
	// that does not ask stays in the tree and ends with the run. The tree lets a process go out of itself
	// alone: a job this process is in still holds it, unless that one allows breakaway too, as a run's does
	// with Cmd.AllowBreakaway and a Start tree's with Detached.AllowBreakaway. The program may ask from its
	// first instruction, so one that left before Foreground returned an error may run on.
	//
	// On every other system it changes nothing.
	AllowBreakaway bool
}

// ForeResult is how a Foreground run ended: End, Code, Signal and Status as Result's say; Left,
// whether the tree held a process other than the program once it had exited, which was then ended,
// or held the program itself past the context's end; and Held, the program where the context's end
// could not end it within Grace and the larger of Left and five seconds, as this process may not
// signal it, or on Unix could not read it. On Unix Left is true too where a process known to be of the
// tree, or the program once it had exited, could not be read, with the read's error: what was left may
// run on. Where the error holds a failed read of all processes, one of the tree that read missed may run
// on with Left false, so ask the error too.
type ForeResult struct {
	Code   int
	End    EndKind
	Signal os.Signal
	Status uint32
	Left   bool
	Held   []HeldProcess
}

// DefaultLeft is Fore.Left when it is zero: a minute, which a test run's processes, that outlive the make
// that started them, are given to end before they are killed.
const DefaultLeft = time.Minute

// errForeUnended is a program the context's end did not end within Grace and the larger of Left and
// five seconds: this process
// may not end it, as a signal is refused a setuid program (EPERM on Unix), or its job cannot be ended
// (Windows), or on Unix its state could not be read, with that read's error beside this one.
var errForeUnended = errors.New("proc: the program still ran past Grace and the larger of Left and five seconds after the context's end, as this process may not end it or could not read its state, and was left running; it is in Held")

var (
	errForeNegative = fmt.Errorf("%w: Grace is negative", ErrRefused)
	errForeSignal   = fmt.Errorf("%w: Forward names a signal no process can catch, or none of this system's", ErrRefused)
)

// Foreground runs f's program in this process's foreground and returns once it has exited and its
// tree is ended: the program exits, then each process the tree still holds, its process group's and
// each one's descendants across groups and sessions (EndTreeID's tree), is ended as Left says, while
// the program is left unreaped, so the id Started gave stays live for a Stop or an EndTreeID from
// another process until then. The context's end ends the tree as Grace says, the result's End then
// EndNone and its error the context's cause; a program the end cannot reach (EPERM, as a setuid one, or
// on Unix one whose state it could not read) is waited for no longer than Grace and the larger of Left and five seconds, then left to run, in Held, and reaped when it exits. On Unix the tree is a process group of this session,
// not the terminal's foreground group: a program of it that reads the terminal is stopped by
// SIGTTIN, and the terminal's signals reach it only by Forward. A tree stopped at the terminal, by
// SIGTTIN or SIGTTOU, is not continued, so a signal passed on to it stays pending, and only the
// context's end, whose SIGKILL ends a stopped process, or a Stop ends the run. A process that left the tree's group, and whose every ancestor in the tree had exited
// before the end, is out of its reach, as EndTree's bound says by system; on Linux the run's cgroup,
// where there is one, is not Foreground's. On Windows the tree's job lets no process leave it unless
// f.AllowBreakaway is set: without it a Start with Detached.Breakaway from inside is ErrNoBreakaway, and
// with it what left outlives the run, but for what the tree as read when the run ends still leads to, as
// that field says. There Foreground returns once each process it killed has exited. One that does not
// exit, stuck in its exit, is waited for five seconds after the kill where the program had exited by itself, and
// after the context's end for ten seconds and the larger of Left and five seconds at most; Left is then true, and the error says so. A system with no tree to name, or
// a Fore refused as Start refuses a Detached, starts nothing, as does a negative Grace, one Windows refuses, or a
// context that has already ended, as Run starts nothing then. A context that ends while macOS's shim is
// still to start a PriorityLow program ends the shim as Grace says, and is the result's reason as above,
// not ErrRefused. A program that could not be started is
// refused as Run refuses it, wrapping ErrRefused, and ErrNotStarted too where the cause is the
// program's own. A program that has started and whose
// tree cannot be named is ended as Start ends one, and as there, where this process ignores SIGCHLD
// and the program has exited by then, nothing is signalled and what it had started runs on.
func Foreground(ctx context.Context, f Fore) (ForeResult, error) {
	return foreground(ctx, f, procFS{dir: procMount}, foreBy())
}

// foreground is Foreground, with proc the mount procOwn checks and by what sends each signal on
// Unix; a test of the package gives stand-ins.
func foreground(ctx context.Context, f Fore, proc procFS, by foreSeams) (ForeResult, error) {
	none := ForeResult{Code: -1}
	if err := unnamed(treeIDHere); err != nil {
		return none, err
	}
	if err := foreRefused(f); err != nil {
		return none, err
	}
	if ctx.Err() != nil {
		return none, fmt.Errorf("proc: the run's context ended before the program started, so it was not started: %w", context.Cause(ctx))
	}
	env := f.Env
	if env == nil {
		env = Bare()
	}
	path, args := f.Path, f.Args
	mode := shimMode(false, lowBySelf && f.Priority == PriorityLow)
	if mode != "" {
		// Through the shim, as Run's start (prepare): the environment goes on a descriptor (startAt).
		path, args = disclaimed(mode, path, args, 3)
	}
	cmd := exec.Command(path, args...) //nolint:gosec,noctx // a path the caller names, never looked up, with arguments no shell reads, or the shim's; the context's end is foreTree's, which ends the whole tree
	cmd.Dir, cmd.Env = f.Dir, append([]string{}, env...)
	if mode != "" {
		cmd.Args[0], cmd.Env = disclaimMark, []string{}
	}
	// The program's stdio is this process's own, handed on: nothing is written here.
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr //nolint:forbidigo // cli.errors.3: Foreground's contract is the program writing to this process's own stdout and stderr
	return foreTree(ctx, f, cmd, env, proc, by)
}

// foreRefused is why f is not run here, or nil.
func foreRefused(f Fore) error {
	nul := func(s string) bool { return strings.IndexByte(s, 0) >= 0 }
	switch {
	case nul(f.Path) || slices.ContainsFunc(f.Args, nul) || slices.ContainsFunc(f.Env, nul) || nul(f.Dir):
		return errNUL
	case f.Grace < 0:
		return errForeNegative
	}
	if err := pathRefused(f.Path); err != nil {
		return err
	}
	if err := priorityRefused(f.Priority); err != nil {
		return err
	}
	if programsOnly {
		if err := unstartable(f.Path, f.Dir); err != nil {
			return err
		}
	}
	return foreHeld(f)
}

// foreEnded is res with the reaped program's end read from cmd, and EndNone where cut, the
// context's cause, ended the run, with that cause joined to err.
func foreEnded(cmd *process, left bool, cut, err error) (ForeResult, error) {
	res := ForeResult{Code: -1, Left: left}
	if cmd.ProcessState != nil {
		res.Code = cmd.ProcessState.ExitCode()
		res.End, res.Signal, res.Status = endOf(cmd.ProcessState)
	}
	if cut != nil {
		res.Code, res.End, res.Signal, res.Status = -1, EndNone, nil, 0
		err = errors.Join(fmt.Errorf("proc: the run's context ended: %w", cut), err)
	}
	return res, err
}

// left is what f's Left asks of a tree's leftovers: whether they are asked to stop before the end,
// and how long they are waited for. Zero is DefaultLeft, and below zero is neither.
func (f Fore) left() (ask bool, wait time.Duration) {
	switch {
	case f.Left < 0:
		return false, 0
	case f.Left == 0:
		return true, DefaultLeft
	}
	return true, f.Left
}
