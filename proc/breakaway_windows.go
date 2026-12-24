//go:build windows

package proc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall" //nolint:depguard // arch.ports.23: the SysProcAttr whose CreationFlags ask to leave the jobs, which package os does not name
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: whether a job holds a process, and what a job allows, are read by the Job Object calls
)

// errNoBreakaway is what Start returns for ErrNoBreakaway, as errStale is for ErrStale, and the two
// after it say which job holds the start.
var (
	errNoBreakaway   = ErrNoBreakaway
	errOwnJobHolds   = fmt.Errorf("%w: the caller's own job does not set JOB_OBJECT_LIMIT_BREAKAWAY_OK", errNoBreakaway)
	errOuterJobHolds = fmt.Errorf("%w: a job outside the caller's own does not let it go", errNoBreakaway)
)

// inAnyJob is whether any job holds the process h names, by IsProcessInJob with no job named.
func inAnyJob(h windows.Handle) (bool, error) { return jobHolds(0, h) }

// jobHolds is whether job, or with 0 any job, holds the process h names, by IsProcessInJob.
func jobHolds(job, h windows.Handle) (bool, error) {
	var in int32
	r, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob").Call(uintptr(h), uintptr(job), uintptr(unsafe.Pointer(&in))) //nolint:gosec // G103: the call writes its answer to in, by its address
	if r == 0 {
		return false, fmt.Errorf("proc: reading whether a job holds a process: %w", err)
	}
	return in != 0, nil
}

// ownJobRefuses is errOwnJobHolds where this process's own job, the innermost it is in, allows no
// breakaway, and nil where it does or this process is in no job. CreateProcess answers such a start
// with ERROR_ACCESS_DENIED, which it answers for much else, so the job is read before anything starts.
func ownJobRefuses() error {
	in, err := inAnyJob(windows.CurrentProcess())
	if err != nil || !in {
		return err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := queryJob(0, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil { //nolint:gosec // G103: the job call fills the struct Windows defines, by its address and size
		return fmt.Errorf("proc: reading the limits of the caller's own job: %w", err)
	}
	if info.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK == 0 {
		return errOwnJobHolds
	}
	return nil
}

// outerJobRefuses is errOuterJobHolds where a leader just made with CREATE_BREAKAWAY_FROM_JOB is
// still in a job of this process's: Windows takes it out of each job from the innermost out, up to
// the first that allows no breakaway, and calls that start a success. The leader cannot be asked, as
// its guard and its tree's job hold it too, and no call reads a job's parents. So a second process is
// made the same way and in no job of go-proc's (asker), which leaves the jobs the leader left and no
// other, and is asked whether any job holds it.
//
// It is asked after the leader is made: a process never leaves a job it is in, so a job this process
// is put in between the two makes a refusal that was not needed, never a leave that was not whole.
// For the same reason a process in no job by then had none as the leader was made, and makes no
// second process. at is detachWith's.
func outerJobRefuses(at func(startStage, int)) error {
	in, err := inAnyJob(windows.CurrentProcess())
	if err != nil || !in {
		return err
	}
	l, end, err := asker()
	if err != nil {
		return fmt.Errorf("proc: starting the process that tells whether the tree left every job: %w", err)
	}
	if at != nil {
		at(stageAsked, l.Pid())
	}
	var read error
	err = l.withHandle(func(h windows.Handle) { in, read = inAnyJob(h) })
	if err = errors.Join(err, read, end()); err != nil {
		return err
	}
	if in {
		return errOuterJobHolds
	}
	return nil
}

// asker starts the second process of outerJobRefuses, and gives it with its end, which ends it and
// waits for it. It is the system's own sort.exe, from the folder GetSystemDirectory names, with no
// console, no environment but the SystemRoot exec adds, and one handle, its stdin: the read end of a
// pipe whose one write end this process holds and no process inherits. sort reads its stdin to the
// end before all else, so where this process dies, by any end, Windows closes that write end and sort
// ends by itself: it is in no job of go-proc's that would end it.
func asker() (*Leader, func() error, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, nil, fmt.Errorf("finding the system's folder: %w", err)
	}
	// Not os.Pipe, whose ends are inheritable until they are told not to be.
	var r, w windows.Handle
	if err := windows.CreatePipe(&r, &w, nil, 0); err != nil {
		return nil, nil, fmt.Errorf("making its stdin: %w", err)
	}
	stdin := os.NewFile(uintptr(r), "|0")
	var none *os.File // a stream with no handle, where a nil one would be the null device (born)
	path := filepath.Join(dir, "sort.exe")
	l, err := born(&process{
		Path: path, Args: []string{path}, Dir: dir, Env: []string{}, Stdin: stdin, Stdout: none, Stderr: none,
		SysProcAttr: &syscall.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB | windows.DETACHED_PROCESS},
	})
	closed := stdin.Close()
	if err != nil {
		return nil, nil, errors.Join(err, closed, windows.CloseHandle(w))
	}
	return l, func() error {
		// One that has ended already refuses the kill, and one the kill fails on ends as its stdin
		// does: where the wait says it is gone, how it went is no fault, and where it does not, the
		// kill's error is given with the wait's.
		killed := l.Kill()
		err := windows.CloseHandle(w)
		_, waited := l.Wait()
		if waited != nil {
			waited = errors.Join(waited, killed)
		}
		return errors.Join(closed, err, waited)
	}, nil
}

// allowBreakaway has the job let go a process of the tree that asks to leave it, where want: never
// one that does not ask.
func (g *group) allowBreakaway(want bool) error {
	if !want {
		return nil
	}
	g.breakaway = true
	if err := holdJob(g.job, Limits{Processes: g.lim.Processes}, true); err != nil {
		return fmt.Errorf("%w: setting the child's job to allow breakaway: %w", errRefused, err)
	}
	return nil
}
