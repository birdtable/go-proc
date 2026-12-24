//go:build windows

package proc

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec" //nolint:depguard // proc is the runner: the leader Start starts is an exec.Cmd
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the console flags and the Job Object calls are in x/sys alone
)

// jobPrefix starts every id Start gives here: a Job Object's name in this session's namespace, which
// only a process of the session opens, before 32 lowercase hex digits drawn at random.
const jobPrefix = `Local\go-proc-tree-`

// The access rights to a job that x/sys does not name, of winnt.h: JOB_OBJECT_QUERY, to read what
// it used and its processes, and JOB_OBJECT_TERMINATE, to end its processes.
const (
	jobQuery     = 0x0004
	jobTerminate = 0x0008
)

// treeIDHere is how this system names a tree: by a Job Object's name.
const treeIDHere = idJob

// errNoJob is an open of a job name no job has.
var errNoJob = errors.New("no job has the name")

// errOtherSession is what the gate returns for ErrOtherSession, as errStale is for ErrStale.
var errOtherSession = ErrOtherSession

// otherSession is a tree id of session of, read in session here: ErrOtherSession and ErrStale, by
// the values each was given at init.
type otherSession struct {
	id       TreeID
	of, here uint32
}

func (e otherSession) Error() string {
	return fmt.Sprintf("proc: tree %s is of session %d, not this process's session %d, so its job is not opened and nothing was signalled", e.id, e.of, e.here)
}

// Unwrap is ErrOtherSession and ErrStale, so a caller that handles ErrStale handles this too.
func (e otherSession) Unwrap() []error { return []error{errOtherSession, errStale} }

// sessionReader reads the session this process runs in. thisSession is the one proc reads it by; a
// test of the package gives one that answers another session.
type sessionReader func() (uint32, error)

// thisSession reads this process's session by ProcessIdToSessionId.
func thisSession() (uint32, error) {
	var s uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &s); err != nil {
		return 0, fmt.Errorf("proc: reading this process's session: %w", err)
	}
	return s, nil
}

// sessionTree is the id of the tree whose job is named name: this process's session, a colon, then
// name, so an id read in another session is told from one of this session before a job is opened.
func sessionTree(name string) (TreeID, error) {
	s, err := thisSession()
	if err != nil {
		return "", err
	}
	return TreeID(strconv.FormatUint(uint64(s), 10) + ":" + name), nil
}

// detachFromTerminal gives the leader no console and a process group of its own, so it outlives the
// window that started it. With no console, none opens: a console program started without the flag
// gets a window of its own that appears and vanishes every time a job starts, or shares the
// caller's, and dies when it closes. The process group keeps Ctrl+C in the caller's window from
// reaching it.
func detachFromTerminal(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
}

// detach starts cmd detached, suspended, in a guard job that ends it if this process dies before the
// tree is whole, and in a Job Object made for it under a name drawn at random, and resumes it once it
// is in that job, so every process it starts is in the job too. The tree's job does not end its
// processes when its handles close: once the guard's kill on close is lifted, the tree outlives this
// process. With EndWithParent it is not lifted, and this process keeps the guard's handle, the only
// one, until the leader is reaped. The leader is given a handle of the tree's job, which keeps the
// name while the leader lives, since Windows drops an object's name once its last handle closes;
// this process closes its own before it returns. A name some job already has is not taken: the job
// is not this one's.
func detach(cmd *process, d Detached, _ procRoot, _ string) (Tree, error) {
	return detachWith(cmd, d, nil)
}

// startStage is a step of a detached start once the leader is in its guard job, at which a test of
// the package acts by detachWith's at.
type startStage string

// The steps of a detached start, in order: the leader made in its guard job and the tree's job,
// suspended; for a Breakaway start by a caller in a job, the process asked whether every job let the
// leader go, alive; the leader given its handle of the tree's job; resumed; and the guard's kill on
// close lifted, or kept for EndWithParent, the tree then whole.
const (
	stageGuarded startStage = "guarded"
	stageAsked   startStage = "asked"
	stageGiven   startStage = "given"
	stageResumed startStage = "resumed"
	stageFreed   startStage = "freed"
)

// detachWith is detach, which reads d's Priority, Breakaway, AllowBreakaway and EndWithParent alone, as
// cmd holds the rest. With AllowBreakaway the tree's job and the guard let go what asks from before
// the leader is in them, as it may ask in its first instruction, before the guard's kill on close is
// lifted. at, given only by a test of the package, is called at each startStage with the leader's
// pid, or at stageAsked the asked process's, before this process closes its handles of the guard and
// the tree's job; production code passes nil.
func detachWith(cmd *process, d Detached, at func(startStage, int)) (Tree, error) {
	if d.Breakaway {
		if err := ownJobRefuses(); err != nil {
			return Tree{}, notStarted(err)
		}
	}
	name := jobName()
	id, err := sessionTree(name)
	if err != nil {
		return Tree{}, notStarted(err)
	}
	job, err := createJob(name)
	if err != nil {
		return Tree{}, notStarted(err)
	}
	if d.AllowBreakaway {
		if err := killOnClose(job, false, true); err != nil {
			return Tree{}, errors.Join(fmt.Errorf("%w: setting the tree's job to allow breakaway: %w", errRefused, err), windows.CloseHandle(job))
		}
	}
	detachFromTerminal(cmd)
	if d.Priority == PriorityReset {
		cmd.SysProcAttr.CreationFlags |= windows.NORMAL_PRIORITY_CLASS
	}
	if d.Breakaway {
		cmd.SysProcAttr.CreationFlags |= windows.CREATE_BREAKAWAY_FROM_JOB
	}
	guard, err := killingJob("leader's guard job", d.AllowBreakaway)
	if err != nil {
		return Tree{}, errors.Join(notStarted(err), windows.CloseHandle(job))
	}
	l, err := admit(guard, job, cmd, d, at)
	err = errors.Join(err, windows.CloseHandle(job))
	if err == nil && d.EndWithParent {
		// A bare handle, which no collector closes, so a Leader dropped or released leaves the tree held.
		l.letGo = func() error { return letGuardGo(guard, d.AllowBreakaway) }
		return Tree{ID: id, Leader: l}, nil
	}
	if err = errors.Join(err, windows.CloseHandle(guard)); err != nil {
		return Tree{}, err
	}
	return Tree{ID: id, Leader: l}, nil
}

// letGuardGo lifts guard's kill on close, then closes this process's handle of it, so what is left of
// the tree runs on. A guard whose kill on close cannot be lifted is left open: closing it would end
// what is left at once, which then ends with this process.
func letGuardGo(guard windows.Handle, allows bool) error {
	if err := liftGuard(guard, allows); err != nil {
		return fmt.Errorf("%w, so what is left of the tree ends with this process", err)
	}
	if err := windows.CloseHandle(guard); err != nil {
		return fmt.Errorf("proc: closing the leader's guard job: %w", err)
	}
	return nil
}

// liftGuard lifts guard's kill on close, keeping what guard lets go.
func liftGuard(guard windows.Handle, allows bool) error {
	if err := killOnClose(guard, false, allows); err != nil {
		return fmt.Errorf("proc: lifting the leader's guard job's kill on close: %w", err)
	}
	return nil
}

// jobName is a name for a tree's job: jobPrefix, then 32 lowercase hex digits drawn at random.
func jobName() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error: it ends the program when it cannot read
	return jobPrefix + hex.EncodeToString(b[:])
}

// admit makes cmd's program, its SysProcAttr set, suspended, in guard and then in job (born), so it
// runs no instruction outside them, gives the leader its handle of job, resumes it, and, without
// d.EndWithParent, lifts guard's kill on close, keeping what guard lets go. While it is still
// suspended the leader is checked: with d.Breakaway, to have left every job of this process's
// (outerJobRefuses), and with PriorityReset, to be in the ordinary class (classRefuses). A leader not
// made is no tree, and nothing runs. A leader that did not leave, is in another class, is not given
// its handle, not resumed, or whose guard is not lifted, is ended with guard, and with what it
// started that did not leave, and reaped: what it costs is the tree, which Start does not give. An
// error before the resume is a refusal (notStarted), as the leader has run nothing, and so is a
// resume's that resumed nothing; one after it is not. at is detachWith's.
func admit(guard, job windows.Handle, cmd *process, d Detached, at func(startStage, int)) (*Leader, error) {
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	l, err := born(cmd, guard, job)
	if err != nil {
		return nil, notStarted(startFault(cmd, err))
	}
	reached := func(s startStage) {
		if at != nil {
			at(s, l.Pid())
		}
	}
	reached(stageGuarded)
	if d.Breakaway {
		err = outerJobRefuses(at)
	}
	if err == nil && d.Priority == PriorityReset {
		err = classRefuses(l)
	}
	if err == nil {
		err = give(job, l)
	}
	err = notStarted(err)
	if err == nil {
		reached(stageGiven)
		err = resume(uint32(l.Pid())) //nolint:gosec // G115: a Windows pid is a DWORD, which os keeps as an int
	}
	if err == nil {
		reached(stageResumed)
		if !d.EndWithParent {
			err = liftGuard(guard, d.AllowBreakaway)
		}
	}
	if err != nil {
		ended := endGuard(guard, l)
		_, reaped := l.Wait()
		return nil, errors.Join(err, ended, reaped)
	}
	reached(stageFreed)
	return l, nil
}

// errClassHeld is a PriorityReset start whose leader a job of the caller's holds in another class.
var errClassHeld = notHeld{fmt.Errorf("%w: a job the caller is in sets the priority class of its processes, so the tree cannot start in the ordinary one, and was not started: %w", ErrRefused, errors.ErrUnsupported)}

// classRefuses is errClassHeld where l, made in NORMAL_PRIORITY_CLASS and still suspended, is in
// another class: a job that limits the class sets it on each process put in the job, over the one the
// process was made in, and that start is a success.
func classRefuses(l *Leader) error {
	var class uint32
	var read error
	err := l.withHandle(func(h windows.Handle) { class, read = windows.GetPriorityClass(h) })
	if err = errors.Join(err, read); err != nil {
		return fmt.Errorf("proc: reading the leader's priority class: %w", err)
	}
	if class != windows.NORMAL_PRIORITY_CLASS {
		return fmt.Errorf("%w: the leader's class was %#x", errClassHeld, class)
	}
	return nil
}

// endGuard ends every process in guard, the leader among them. A guard that cannot be ended has its
// leader killed by its own handle, so the wait after it returns.
func endGuard(guard windows.Handle, l *Leader) error {
	err := windows.TerminateJobObject(guard, 1)
	if err == nil {
		return nil
	}
	return errors.Join(fmt.Errorf("proc: ending the leader's guard job: %w", err), l.Kill())
}

// give puts a handle of job in the leader, made and suspended, with the right to wait on the job
// alone and not inheritable, so the job's name lives while the leader does. The handle is put there
// by DuplicateHandle into the leader, and is never one this process marks inheritable: a process
// another goroutine of this process starts with every inheritable handle handed on, as any code
// outside exec may, would take that handle too, keep the job's name after the leader is reaped, and
// so have Stop end the job of a tree whose leader is gone, and Interrupt answer it as live. The
// leader is reached by the handle CreateProcess gave, which has the right to put a handle in it.
func give(job windows.Handle, l *Leader) error {
	var given error
	err := l.withHandle(func(leader windows.Handle) {
		var held windows.Handle
		given = windows.DuplicateHandle(windows.CurrentProcess(), job, leader, &held, windows.SYNCHRONIZE, false, 0)
	})
	if err = errors.Join(err, given); err != nil {
		return fmt.Errorf("proc: giving the leader a handle of its job: %w", err)
	}
	return nil
}

// createJob makes a Job Object named name, and refuses a name a job already has, which CreateJobObject
// would open in its place. x/sys's CreateJobObject does not say which it did, so the call is made
// here, where its last error is read with it.
func createJob(name string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, fmt.Errorf("proc: the tree's job name: %w", err)
	}
	r, _, callErr := windows.NewLazySystemDLL("kernel32.dll").NewProc("CreateJobObjectW").Call(0, uintptr(unsafe.Pointer(p))) //nolint:gosec // G103: the call takes the name Windows reads, by its address
	job := windows.Handle(r)
	switch {
	case job == 0:
		return 0, fmt.Errorf("proc: making the tree's job: %w", callErr)
	case errors.Is(callErr, windows.ERROR_ALREADY_EXISTS):
		return 0, errors.Join(fmt.Errorf("proc: the tree's job name %s is a job's already, not this one's", name), windows.CloseHandle(job))
	}
	return job, nil
}

// openJob opens the Job Object named name with access. A name no job has is errNoJob.
func openJob(access uint32, name string) (windows.Handle, error) {
	job, err := openJobObject(access, name)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return 0, errNoJob
	}
	return job, err
}

// treeJob opens the job id names with access. An id Start does not give here, one with no session
// among them, is errTreeID; one of another session than the one here reads is otherSession, before
// any job is opened; and one whose job is gone is ErrStale.
func treeJob(id TreeID, here sessionReader, access uint32) (windows.Handle, error) {
	of, name, ok := jobOf(id)
	if !ok {
		return 0, errTreeID
	}
	s, err := here()
	if err != nil {
		return 0, err
	}
	if of != s {
		return 0, otherSession{id: id, of: of, here: s}
	}
	job, err := openJob(access, name)
	switch {
	case errors.Is(err, errNoJob):
		return 0, errStale
	case err != nil:
		return 0, fmt.Errorf("proc: opening the job of tree %s: %w", id, err)
	}
	return job, nil
}

// killer is how Stop ends a job: terminate is TerminateJobObject, and session reads the session an
// id is checked against, thisSession; a test of the package gives a terminate that counts and a
// session that is another.
type killer struct {
	terminate func(job windows.Handle, code uint32) error
	session   sessionReader
}

// ender is the killer Stop uses.
func ender() killer { return killer{terminate: windows.TerminateJobObject, session: thisSession} }

// place is "": a tree id here is a session and a Job Object's name, which treeJob checks itself,
// and carries no boot and no namespace.
func place(procRoot) (string, error) { return "", nil }

// stopTree ends the job id names by k. The job's name is gone once no process holds a handle of it,
// the leader's among them, and a name is drawn at random, so a name that opens is the tree's.
func stopTree(id TreeID, k killer) error {
	_, err := inJob(id, k.session, jobTerminate, "stopping", func(job windows.Handle) (struct{}, error) { return struct{}{}, k.terminate(job, 1) })
	return err
}

// inJob opens the job id names with access, checked against the session here reads, acts on it by
// act and closes it. A failed act or close is an error that says what it was doing to tree id, given
// with what act gave, as an ending says what it ended and what is alive beside its error. One treeJob
// refuses is treeJob's own, with a zero value.
func inJob[T any](id TreeID, here sessionReader, access uint32, doing string, act func(windows.Handle) (T, error)) (T, error) {
	job, err := treeJob(id, here, access)
	if err != nil {
		var none T
		return none, err
	}
	v, err := act(job)
	if err = errors.Join(err, windows.CloseHandle(job)); err != nil {
		return v, fmt.Errorf("proc: %s tree %s: %w", doing, id, err)
	}
	return v, nil
}

// treeName is whether name is a job name Start gives here: jobPrefix, then 32 lowercase hex digits.
func treeName(name string) bool {
	hexed, ok := strings.CutPrefix(name, jobPrefix)
	return ok && len(hexed) == 32 && strings.Trim(hexed, "0123456789abcdef") == ""
}

// jobOf reads id as Start gives it here: a session, a colon at the first, then a job's name. The
// session is a uint32 in decimal, with no sign and no leading zero; anything else, a job's name with
// no session among it, is not ok. The session is only compared, never part of the name opened.
func jobOf(id TreeID) (session uint32, name string, ok bool) {
	s, name, cut := strings.Cut(string(id), ":")
	n, err := strconv.ParseUint(s, 10, 32) // base 10 refuses a sign, an underscore and an empty s
	if !cut || !treeName(name) || err != nil || (len(s) > 1 && s[0] == '0') {
		return 0, "", false
	}
	return uint32(n), name, true
}

// stopAt is stopTree: a job's name carries no place, so here is not read.
func stopAt(id TreeID, _ procRoot, _ string, k killer) error { return stopTree(id, k) }

// errNoInterrupt is Interrupt of a live tree here: there is no way to send it a signal it can catch.
var errNoInterrupt = fmt.Errorf("a tree Start started has no console (DETACHED_PROCESS), and Windows delivers CTRL_BREAK_EVENT only to processes that share the sender's console, so nothing was sent and the tree runs on: %w", errors.ErrUnsupported)

// interruptAt sends nothing: it checks id and opens its job as stopTree does, with the right to
// query it alone and none to end it, so an id Start does not give is errTreeID and one whose job is
// gone ErrStale, then closes the job and answers errNoInterrupt. k's terminate is not called; its
// session is the one the id is checked against.
func interruptAt(id TreeID, _ procRoot, _ string, k killer) error {
	_, err := inJob(id, k.session, jobQuery, "interrupting", func(windows.Handle) (struct{}, error) { return struct{}{}, errNoInterrupt })
	return err
}
