//go:build windows

package proc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec" //nolint:depguard // proc is the runner: a child's exit other than 0 is an exec.ExitError, as Run reads it
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: proc is the host layer for a child's tree, and the Job Object calls are in x/sys alone
	"golang.org/x/term"        //nolint:depguard // arch.shared.7: proc tells a run's Stdin from a terminal, not for styling; x/term's IsTerminal in place of a hand-written copy
)

// A group is a child's Job Object: set to kill every process in it when its last handle closes,
// with no breakaway allowed, so the child and every process it starts stay in it until the job is
// ended; only with Cmd.AllowBreakaway may one that asks to leave it do so (allowBreakaway), and one
// that does not ask stays. The child is assigned to the job before a single instruction of it
// runs. A job ends its processes by its handle, not by a pid, so a kill after the child is reaped reaches nothing else;
// and when this process dies, its handle closes and the job kills what is in it. That holds a
// program that does not take the job's handle, as Limits.TreeMemory says of its limits: a process
// of the tree may duplicate it from this process and keep it open, which keeps the job and itself
// alive past this process, or allow breakaway or clear kill-on-close by it.
type group struct {
	cmd *process
	job windows.Handle
	// leader is the child born made in the job, and ctxEnd what watchCtx made of the context's end,
	// nil where the context never ends.
	leader *Leader
	ctxEnd chan ctxEnd
	// pinned is a handle of the child's own, taken before it runs and closed with the job, after
	// jobLeft has read: the leader closes its handle once its wait returns, and Windows reuses no pid
	// while a handle of its process is open, so the child's pid in the job's listing names the child
	// alone (holdLeader). 0 until held.
	pinned windows.Handle
	mu     sync.Mutex
	// ended is set once the job is closed.
	ended bool
	// cut is set once a cancel ended the job.
	cut bool
	// killed is set once terminate ended the job. Set by the child's exit, it has wait wait for the job
	// to hold no process before it reads what is left; live is the job's count of active processes that
	// wait reads, which a test of the package plants.
	killed bool
	live   func() (int, error)
	// kept is each process terminate found in the job before it ended it, open until stop, and over
	// whether one has ended, by its handle, which wait asks after the count and a test of the package
	// plants.
	kept []keptProcess
	over func(windows.Handle) bool
	// peak is the job's PeakProcessMemoryUsed, read as the job ends, and peakRead whether it was.
	peak     uint64
	peakRead bool
	// watch reads what the job says of its limits; nil for a job held to none.
	watch *jobWatch
	// lim is what start holds the job to once the child is made in it, TreeMemory among them.
	lim Limits
	// breakaway is whether the job lets a process that asks leave it, which each set of its limits
	// says again, as a set replaces the last (allowBreakaway).
	breakaway bool
	// left is whether the job held a live process once the child's wait returned, and held what
	// it held then (jobLeft).
	left bool
	held []HeldProcess
	// countLag is added to the first laggedCounts counts of the job's active processes jobLeft
	// reads: 0 but in a test of the package (useCountLag).
	countLag int
	// grace is how long the child's group has between the CTRL_BREAK_EVENT of a cancel and the
	// job's kill; zero sends none. Run gives one only to a run with Terminal, from a process with a
	// console (graceHeld).
	grace time.Duration
	// running is set once the child is in the job and resumed: a cancel before it sends no break,
	// as run ends the child before it runs.
	running bool
	// late is the job's kill a cancel with a grace leaves for later, fired closed once it has run,
	// and lateErr how it went, read only after fired. unsent is why the break was not sent, the
	// job then killed at once.
	late    *time.Timer
	fired   chan struct{}
	lateErr error
	unsent  error
}

// grouped makes the job for cmd, held to lim, and makes the context's end end it; hit is called each
// time the job says its tree passed a limit. With a grace, which Run gives only a run with Terminal
// from a process with a console, the context's end sends the child's group CTRL_BREAK_EVENT and
// kills the job grace later; with none it kills the job at once. drain has no meaning here: the
// job's kill reaches every process of it. With noTerminal, a run without Terminal, cmd
// starts with a console of its own that no window shows (CREATE_NO_WINDOW), not this process's. DETACHED_PROCESS, Start's, is
// not taken: a process with no console that starts a console program gets that program a console of
// its own, and its window, for each one, where a hidden console is shared by the programs it starts.
func grouped(cmd *process, grace, _ time.Duration, lim Limits, hit func(), noTerminal bool) (*group, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: making the child's job: %w", errRefused, err)
	}
	// TreeMemory waits for start: CreateProcess charges the program's image to the job it makes it in,
	// so a limit below that would fail the start with ERROR_COMMITMENT_LIMIT, and name no limit.
	if err := holdJob(job, Limits{Processes: lim.Processes}, false); err != nil {
		return nil, errors.Join(fmt.Errorf("%w: setting the child's job to kill on close, and its limits: %w", errRefused, err), windows.CloseHandle(job))
	}
	g := &group{cmd: cmd, job: job, live: liveOf(job), over: hasEnded, grace: grace, lim: lim}
	if lim != (Limits{}) {
		if g.watch, err = watch(job, hit); err != nil {
			return nil, errors.Join(notStarted(err), windows.CloseHandle(job))
		}
	}
	flags := uint32(windows.CREATE_SUSPENDED | windows.CREATE_NEW_PROCESS_GROUP)
	if noTerminal {
		flags |= windows.CREATE_NO_WINDOW
	}
	// exec takes no ExtraFiles on Windows: their handles go to the child as Windows inherits them,
	// each as it is (Cmd.ExtraFiles).
	inherited := make([]syscall.Handle, 0, len(cmd.ExtraFiles))
	for _, f := range cmd.ExtraFiles {
		inherited = append(inherited, syscall.Handle(f.Fd()))
	}
	cmd.ExtraFiles = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags, AdditionalInheritedHandles: inherited}
	return g, nil
}

// holdJob sets job to end what is in it when its last handle closes, and holds it to lim. With
// breakaway it lets go a process made with CREATE_BREAKAWAY_FROM_JOB, and never, by
// JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK, one that did not ask.
func holdJob(job windows.Handle, lim Limits, breakaway bool) error {
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if breakaway {
		info.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	}
	limit(&info, lim)
	return setJob(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil) //nolint:gosec // G103: the job call takes the struct Windows defines, by its address and size
}

// setJob sets job's information of class to the struct Windows defines for it, at info and of size
// bytes. The struct goes by its address as a uintptr, which the compiler does not take for a
// pointer: called plainly, x/sys's call leaves the struct on the caller's stack, and a stack grown
// on the way to the system call is copied elsewhere, so Windows reads the old stack, freed, and sets
// whatever it finds there. go:uintptrescapes puts the struct on the heap, which does
// not move, and keeps it live until the call returns. between, given only by a test of the package,
// runs in the call before the system call; production code passes nil.
//
//go:uintptrescapes
func setJob(job windows.Handle, class uint32, info uintptr, size uint32, between func()) error {
	if between != nil {
		between()
	}
	_, err := windows.SetInformationJobObject(job, class, info, size)
	return err
}

// killingJob makes a job with no name, which no other process opens, set to end what is in it when
// its last handle closes, and to let go a process that asks to leave it where allows. what names the
// job in an error.
func killingJob(what string, allows bool) (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("proc: making the %s: %w", what, err)
	}
	if err := killOnClose(job, true, allows); err != nil {
		return 0, errors.Join(fmt.Errorf("proc: setting the %s to kill on close: %w", what, err), windows.CloseHandle(job))
	}
	return job, nil
}

// killOnClose sets job to end what is in it when its last handle closes, or not to, with on false,
// and to let go a process that asks to leave it where allows, never one that does not ask. It clears
// every other limit of job.
func killOnClose(job windows.Handle, on, allows bool) error {
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if on {
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	}
	if allows {
		info.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	}
	return setJob(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil) //nolint:gosec // G103: the job call takes the struct Windows defines, by its address and size
}

// queryJob reads job's information of class into the struct Windows defines for it, at info and of
// size bytes, as setJob sets it, with go:uintptrescapes and between as setJob has them.
//
//go:uintptrescapes
func queryJob(job windows.Handle, class int32, info uintptr, size uint32, between func()) error {
	if between != nil {
		between()
	}
	return windows.QueryInformationJobObject(job, class, info, size, nil)
}

// start makes the child in the job, suspended (born), so it runs no instruction outside it, holds a
// handle of it (holdLeader), holds the job to TreeMemory, so a limit below what the program needs
// ends it running, WhyLimit, watches ctx as exec's Start would (watchCtx), and resumes the child. A
// ctx already ended starts nothing and is its error, as exec's Start gives it. A child that cannot be
// held or resumed is ended with the job and reaped, and one whose ctx ended while it was suspended is
// ended with the job, before it runs. Each error but the ctx's own is a refusal (notStarted), as the
// child was not made or is still suspended, unless resume says that it may have run.
func (g *group) start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return errors.Join(err, g.stop())
	}
	l, err := born(g.cmd, g.job)
	if err != nil {
		return errors.Join(notStarted(startFault(g.cmd, err)), g.stop())
	}
	g.leader = l
	if g.pinned, err = holdLeader(l); err != nil {
		return errors.Join(notStarted(err), g.stop(), g.reap())
	}
	if g.lim.TreeMemory > 0 {
		if err := holdJob(g.job, g.lim, g.breakaway); err != nil {
			return errors.Join(notStarted(fmt.Errorf("proc: holding the child's job to its memory limit: %w", err)), g.stop(), g.reap())
		}
	}
	if ctx.Done() != nil {
		g.ctxEnd = make(chan ctxEnd)
		go g.watchCtx(ctx, g.ctxEnd)
	}
	if err := g.run(); err != nil {
		return errors.Join(err, g.stop(), g.reap())
	}
	return nil
}

// ctxEnd is what the context's end came to, as exec's watch gives it to exec's Wait: the error the
// run's wait takes where the child's exit gives none, and the timer of the leader's kill, which the
// wait stops.
type ctxEnd struct {
	err   error
	timer *time.Timer
}

// watchCtx is exec's watch of a Cmd's context, with cancel for the Cmd's Cancel and the Cmd's
// WaitDelay: until the child is reaped (reap takes an end from ends), the context's end calls cancel,
// and WaitDelay later, with the child not yet reaped, kills the leader. The error is exec's: the
// context's own once cancel returns nil, none where the job had ended, and a cancel or a kill that
// failed, wrapped as exec wraps it.
func (g *group) watchCtx(ctx context.Context, ends chan<- ctxEnd) {
	select {
	case ends <- ctxEnd{}:
		return
	case <-ctx.Done():
	}
	var err error
	if cancelled := g.cancel(); cancelled == nil {
		err = ctx.Err()
	} else if !errors.Is(cancelled, os.ErrProcessDone) {
		err = fmt.Errorf("exec: canceling Cmd: %w", cancelled)
	}
	if g.cmd.WaitDelay == 0 {
		ends <- ctxEnd{err: err}
		return
	}
	timer := time.NewTimer(g.cmd.WaitDelay)
	select {
	case ends <- ctxEnd{err: err, timer: timer}:
		return
	case <-timer.C:
	}
	if killed := g.leader.Kill(); killed != nil && !errors.Is(killed, os.ErrProcessDone) {
		err = fmt.Errorf("exec: killing Cmd: %w", killed)
	}
	ends <- ctxEnd{err: err}
}

// reap waits for the child and reaps it, as exec's Wait does: an exit other than 0 is an
// *exec.ExitError, cmd.ProcessState is set, and a context's end the child's exit does not explain is
// the error.
func (g *group) reap() error {
	state, err := g.leader.Wait()
	if err == nil && !state.Success() {
		err = &exec.ExitError{ProcessState: state}
	}
	g.cmd.ProcessState = state
	if g.ctxEnd != nil {
		end := <-g.ctxEnd
		if end.timer != nil {
			end.timer.Stop()
		}
		if err == nil {
			err = end.err
		}
	}
	return err
}

// run resumes the child, in the job, holding the lock cancel takes. watchCtx calls cancel from a
// goroutine of its own as soon as the child is made, so the context's end comes before the child is
// resumed, or once it runs there, and never between, where the job's end would leave no thread to
// resume. When it came before, the job is ended here, which ends the child, suspended in it. The run
// goes on to reap it as a run its context ended.
func (g *group) run() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cut {
		if err := windows.TerminateJobObject(g.job, 1); err != nil {
			return notStarted(fmt.Errorf("proc: ending the child's job, whose context ended before the child ran: %w", err))
		}
		return nil
	}
	err := resume(uint32(g.leader.Pid())) //nolint:gosec // G115: a Windows pid is a DWORD, which os keeps as an int
	g.running = err == nil
	return err
}

// holdLeader is a handle of l's child of its own, which waits for its end and nothing more,
// duplicated from the leader's while the leader holds it.
func holdLeader(l *Leader) (windows.Handle, error) {
	var h windows.Handle
	var held error
	err := l.withHandle(func(lh windows.Handle) {
		self := windows.CurrentProcess()
		held = windows.DuplicateHandle(self, lh, self, &h, windows.SYNCHRONIZE, false, 0)
	})
	if err = cmp.Or(err, held); err != nil {
		return 0, fmt.Errorf("proc: holding a handle of the child until its job is read: %w", err)
	}
	return h, nil
}

// cancel is the context's end: unless the job is closed, it ends every process in the job, or with
// a grace sends the child's group CTRL_BREAK_EVENT and ends the job once the grace is gone. A break
// that cannot be sent ends the job at once, and why is the run's error (unsent). A child not yet
// running is sent no break: run ends it before it runs.
func (g *group) cancel() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ended {
		return os.ErrProcessDone
	}
	g.cut = true
	if g.grace == 0 || g.late != nil || !g.running {
		return g.terminate()
	}
	if err := g.sendBreak(); err != nil {
		if !errors.Is(err, os.ErrProcessDone) {
			g.unsent = err
		}
		return g.terminate()
	}
	fired := make(chan struct{})
	g.fired = fired
	g.late = time.AfterFunc(g.grace, func() {
		defer close(fired)
		g.lateErr = g.kill()
	})
	return nil
}

// sendBreak sends CTRL_BREAK_EVENT to the child's group, whose id is the child's pid, as the child
// leads a group of its own (CREATE_NEW_PROCESS_GROUP), holding the child's handle while it sends so
// the pid names no other process. A group id of 0 would be every process on this console, this
// one with them, so none is sent to it. Windows sends the break to the processes of the group that
// share this process's console: a process of the tree that made a group or a console of its own is
// sent none, and is ended with the job. A child that has exited is os.ErrProcessDone.
func (g *group) sendBreak() error {
	pid := g.cmd.Process.Pid
	if pid <= 0 {
		return fmt.Errorf("proc: the child's pid is %d, which names no group of its own, so it is sent no CTRL_BREAK_EVENT and its job is ended at once", pid)
	}
	var sent error
	err := g.cmd.Process.WithHandle(func(uintptr) {
		sent = windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(pid)) //nolint:gosec // G115: a Windows pid is a DWORD, which os keeps as an int
	})
	if errors.Is(err, os.ErrProcessDone) {
		return err
	}
	if err = cmp.Or(err, sent); err != nil {
		return fmt.Errorf("proc: sending the child's group CTRL_BREAK_EVENT, so its job was ended at once, with no grace: %w", err)
	}
	return nil
}

// kill ends every process in the job, unless the job is closed: the job's end a grace left for later.
func (g *group) kill() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ended {
		return os.ErrProcessDone
	}
	return g.terminate()
}

// terminate ends every process in the job, the caller holding the lock, and notes that it did. It
// first opens each process the job lists, for wait to wait for: the job's count can reach none before
// a process it ended has, and only the process's own handle says that it has. It is ended by the
// job alone, never by its pid. A process started between the listing and the job's end, one that
// could not be opened, and each one of a job that could not be listed, are waited for by the count
// alone.
func (g *group) terminate() error {
	if pids, err := listed(g.job); err == nil {
		g.kept = keepEach(g.job, pids, g.kept)
	}
	if err := windows.TerminateJobObject(g.job, 1); err != nil {
		return fmt.Errorf("proc: ending the child's job: %w", err)
	}
	g.killed = true
	return nil
}

// wasKilled is whether terminate ended the job.
func (g *group) wasKilled() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.killed
}

// holdParent does nothing: every run's job already ends its whole tree when the caller dies
// (EndWithParent). The job is made with no inheritable handle and the caller holds its only one,
// which the kernel closes at the caller's death, by any end, and the job is set to kill on close
// (holdJob).
func (*group) holdParent(bool, []string, func(int)) {}

// heldParent is nil: the job needs no reaper.
func (*group) heldParent() error { return nil }

// reaperLost is nil: the job needs no reaper.
func (*group) reaperLost() error { return nil }

// wasCut is whether a cancel ended the job.
func (g *group) wasCut() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cut
}

// wait reaps the child, reads whether the job still holds a live process, then ends and closes the
// job, so a process the child left running ends with it: a child that exits within its grace ends
// the grace, and the rest of its tree is ended then. An end a cancel left for later is stopped, or
// waited for when it has begun. killed is how the job's ends went, a break that could not be sent
// with them, and waited is the reap's, as exec's Wait gives it.
//
// The job's end only starts each process's, so wait then waits until each has ended, once and for a
// bounded time (settle): before it reads what is left, where a cancel had ended the job, so a process
// only late to exit is not left; and after it, where the child exited and left a process, which is
// ended here, or where the kill a grace left for later came between the two. A process that has not
// ended at the bound is left. A job the child left empty is waited for in neither. The lock is not
// held through the wait.
func (g *group) wait() (killed, waited error) {
	waited = g.reap()
	cut := g.wasKilled()
	var late []HeldProcess
	if cut {
		late = g.settle()
	}
	g.left, g.held = jobLeft(g.job, g.leader.Pid(), g.countLag)
	// A kill that fails here is stop's to say, which ends the job again.
	if !cut && (g.left && g.kill() == nil || g.wasKilled()) {
		late = g.settle()
	}
	g.leave(late)
	killed = g.stop()
	g.mu.Lock()
	timer, fired, unsent := g.late, g.fired, g.unsent
	g.mu.Unlock()
	if timer != nil && !timer.Stop() {
		<-fired
		killed = errors.Join(killed, gone(g.lateErr))
	}
	return errors.Join(unsent, killed), waited
}

// settle waits, once terminate ended the job, until the job counts no process and each process kept
// has ended, for up to endSettle in all, as long as Unix's kills of a group go on. It gives the kept
// that had not ended by then. A count that cannot be read ends the count's part of the wait alone.
func (g *group) settle() []HeldProcess {
	deadline := time.Now().Add(endSettle)
	emptiedBy(g.live, deadline)
	g.mu.Lock()
	kept := g.kept
	g.mu.Unlock()
	return unended(kept, g.over, deadline)
}

// leave adds each of late, a process the kill had not ended at settle's bound, to what is left, but
// one jobLeft named.
func (g *group) leave(late []HeldProcess) {
	for _, p := range late {
		g.left = true
		if !slices.ContainsFunc(g.held, func(h HeldProcess) bool { return h.Pid == p.Pid }) {
			g.held = append(g.held, p)
		}
	}
}

// leftOver is whether the job held a live process once the child's wait returned, and the wait after
// a cancel's kill with it.
func (g *group) leftOver() bool { return g.left }

// heldOver is what the job held once the child's wait returned, as jobLeft named it.
func (g *group) heldOver() []HeldProcess { return g.held }

// stop reads the job's peak, then ends every process in the job, reads what the job said of its
// limits to its end, and closes the job, the child's handle held and each process's kept; a second
// stop does nothing. The job keeps its peak until its handle closes, so the reading is the run's
// whole, whatever ended the job before it. It waits for no process: wait has.
func (g *group) stop() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ended {
		return nil
	}
	g.ended = true
	var ended, released error
	g.peak, g.peakRead = jobPeak(g.job)
	if err := windows.TerminateJobObject(g.job, 1); err != nil {
		ended = fmt.Errorf("proc: ending the child's job: %w", err)
	}
	if g.pinned != 0 {
		released = windows.CloseHandle(g.pinned)
	}
	for _, k := range g.kept {
		released = errors.Join(released, windows.CloseHandle(k.h))
	}
	g.kept = nil
	return errors.Join(ended, g.watch.stop(), windows.CloseHandle(g.job), released)
}

// limited is whether the job said its tree passed a limit, read once the job is stopped.
func (g *group) limited() bool { return g.watch.limited() }

// inCgroup places nothing: the job holds the tree here, and no run has a cgroup.
func (*group) inCgroup(*runCgroup) error { return nil }

// startFailed is err as it is: start has said which of its errors are refusals (notStarted), as a
// step after the program's resume can fail too, and the program may have run by then.
func (*runCgroup) startFailed(err error) error { return err }

// resume resumes the threads of process pid, started suspended with the one thread. born closes
// the thread's handle CreateProcess gave it, so the thread is found by a snapshot of its owner. An
// error with no thread resumed is a refusal (resumedErr), as the process has run nothing; one that
// comes after is not, as the process may have run by then.
func resume(pid uint32) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return notStarted(fmt.Errorf("proc: listing the threads to resume the child: %w", err))
	}
	ran, err := resumed(snap, pid)
	return resumedErr(pid, ran, errors.Join(err, windows.CloseHandle(snap)))
}

// resumedErr is resume's error for process pid, of which a thread was resumed, ran, or none was, and
// err what went wrong: a refusal where none was, nil err too, and else err as it is.
func resumedErr(pid uint32, ran bool, err error) error {
	switch {
	case ran:
		return err
	case err == nil:
		err = fmt.Errorf("proc: no thread of the child %d to resume", pid)
	}
	return notStarted(err)
}

// resumed resumes each thread of process pid in the snapshot snap, and says whether it resumed one,
// with an error too: the process may have run from then on.
func resumed(snap windows.Handle, pid uint32) (ran bool, _ error) {
	var te windows.ThreadEntry32
	te.Size = uint32(unsafe.Sizeof(te))
	var err error
	for err = windows.Thread32First(snap, &te); err == nil; err = windows.Thread32Next(snap, &te) {
		if te.OwnerProcessID != pid {
			continue
		}
		th, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, te.ThreadID)
		if err != nil {
			return ran, fmt.Errorf("proc: opening the child's thread %d: %w", te.ThreadID, err)
		}
		_, err = windows.ResumeThread(th)
		ran = ran || err == nil
		if err = errors.Join(err, windows.CloseHandle(th)); err != nil {
			return ran, fmt.Errorf("proc: resuming the child's thread %d: %w", te.ThreadID, err)
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return ran, fmt.Errorf("proc: listing the child's threads: %w", err)
	}
	return ran, nil
}

// bareNames are the names Bare gives a child here: PATH, LANG, the home names, and systemNames.
func bareNames() []string {
	return append([]string{"PATH", "LANG", "USERPROFILE", "HOMEDRIVE", "HOMEPATH"}, systemNames()...)
}

// systemNames are the names a child here needs to start, or to find the system's own files, beyond
// PATH, LANG and the home names: SystemRoot, without which a Windows program may fail to load, and
// ProgramData, without which System32's OpenSSH exits 255 before it writes a byte. Each is
// machine-wide, the same for every account here, so none is the person's.
func systemNames() []string { return []string{"SystemRoot", "ProgramData"} }

// envKey is an environment name as Windows compares it: without case.
func envKey(name string) string { return strings.ToUpper(name) }

// programsOnly is whether Run starts only a program file, .exe or .com by its name: Windows runs a
// batch file through cmd.exe, and a script through a program of its own, each reading its command
// line by rules of its own, not the ones exec quotes Args for, so an Arg such as &calc runs a
// second command.
const programsOnly = true

// graceHeld is whether a run's tree is sent a signal it can catch before the kill, so a Grace
// above zero is held, not refused (errNoGrace): on Windows, a run with terminal alone, while this
// process has a console. A CTRL_BREAK_EVENT reaches only the processes that share the sender's
// console, and a run without Terminal has a console of its own (CREATE_NO_WINDOW).
func graceHeld(terminal bool) bool { return terminal && hasConsole() }

// hasConsole is whether this process has a console: CONOUT$, the console's output, opens only in
// a process attached to one.
func hasConsole() bool {
	f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	return f.Close() == nil
}

// isTerminal is whether f is a terminal: a console, as term.IsTerminal reads it, by GetConsoleMode,
// which takes a console's input or output and no pipe or file; or the pipe of an MSYS or Cygwin
// pty, which a program under mintty with pseudo consoles off has in place of a console (msysPty). A
// pipe whose name does not come within pipeNameWithin, as none does while a Read is pending on it,
// cannot be told from a pty's, nor can a Stdin whose type, or whose pipe's name, Windows does not
// give: each is the error ptyPipe gives, which wraps ErrRefused.
func isTerminal(f *os.File) (bool, error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return false, nil
	}
	is := false
	var unanswered error
	if err := raw.Control(func(h uintptr) {
		if term.IsTerminal(int(h)) {
			is = true
			return
		}
		is, unanswered = ptyPipe(windows.Handle(h))
	}); err != nil {
		return false, nil
	}
	return is, unanswered
}

// fileNameInfo is FILE_NAME_INFO with room for a name of MAX_PATH UTF-16 units: the name's length
// in bytes, then the name, with no NUL.
type fileNameInfo struct {
	Length uint32
	Name   [windows.MAX_PATH]uint16
}

// ptyPipe is whether h is a pipe whose name, as FileNameInfo gives it, is an MSYS or Cygwin pty's,
// as ptyAnswer reads what Windows answers. The name is asked by pipeName, within pipeNameWithin,
// and one that does not come by then is its error, errPipeNameUnanswered. A type Windows does not
// give, a name it refuses to give, and a name the struct has no room for cannot be told from a
// pty's, and are refused with errStdinUntold. A handle of 0 is no pty's and asks nothing.
func ptyPipe(h windows.Handle) (bool, error) {
	// A handle of 0 is what Windows gives a process that has no stdin, a service's or a detached
	// program's, and os.Stdin is then a file of it; syscall.StartProcess passes the child nothing
	// for it, so the child has nothing to read as a terminal. GetFileType fails on it, and that
	// failure is not a Stdin left untold.
	if h == 0 {
		return false, nil
	}
	kind, err := windows.GetFileType(h)
	return ptyAnswer(err, kind == windows.FILE_TYPE_PIPE, func() (uint32, []uint16, error) {
		info, err := pipeName(h, pipeNameWithin)
		return info.Length, info.Name[:], err
	})
}

// brokenPipe is whether err is a write to a pipe no process reads any more, as a program that
// exited before it read all its stdin leaves it: Windows says so in either of two ways.
func brokenPipe(err error) bool {
	return errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_NO_DATA)
}

// nestedFault is nil: this system's kill reads no tree of nested processes.
func (*group) nestedFault() error { return nil }

// useProcs does nothing: this system reads no proc mount at a kill.
func (*group) useProcs(func(func(procRoot) error) error, entryRead) {}

// useCountLag makes lag what the group adds to each count of its job's active processes jobLeft
// reads. Only a test of the package gives one other than 0, by Cmd's seams.
func (g *group) useCountLag(lag int) { g.countLag = lag }
