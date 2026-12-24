//go:build windows

package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the tree's Job Object is made and closed by x/sys alone
)

// errForeHere is a Fore with a Forward or a Grace here: Windows sends a tree nothing it can catch, so
// either would be no time given.
var errForeHere = notHeld{fmt.Errorf("%w: Forward or Grace is set, and this system sends a tree nothing it can catch: %w", ErrRefused, errors.ErrUnsupported)}

// foreHeld is errForeHere for a Fore with a Forward or a Grace, or nil.
func foreHeld(f Fore) error {
	if len(f.Forward) > 0 || f.Grace > 0 {
		return errForeHere
	}
	return nil
}

// foreTree starts cmd, sharing this process's console and its process group, in a Job Object made
// for it under a name drawn at random, as Start does (admit), names its tree by that name, and runs
// it to its end: the context's end ends the tree, and once the leader has exited what the tree
// holds is ended as EndTreeID ends it. This process holds the job open until then, so its name, the
// tree's id, outlives the leader. With AllowBreakaway the job and the guard let go what asks from
// before the leader is in them, as detachWith's do.
func foreTree(ctx context.Context, f Fore, cmd *process, env []string, _ procFS, by foreSeams) (res ForeResult, err error) {
	res = ForeResult{Code: -1}
	name := jobName()
	id, err := sessionTree(name)
	if err != nil {
		return res, notStarted(err)
	}
	job, err := createJob(name)
	if err != nil {
		return res, notStarted(err)
	}
	defer func() { err = errors.Join(err, windows.CloseHandle(job)) }()
	if f.AllowBreakaway {
		if err := killOnClose(job, false, true); err != nil {
			return res, fmt.Errorf("%w: setting the tree's job to allow breakaway: %w", errRefused, err)
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{}
	var l *Leader
	// The class goes in the creation flags, which admit keeps (startAt); Windows has no shim to check.
	_, err = startAt(cmd, f.Priority, env, func() error {
		guard, err := killingJob("leader's guard job", f.AllowBreakaway)
		if err != nil {
			return notStarted(err)
		}
		l, err = admit(guard, job, cmd, Detached{AllowBreakaway: f.AllowBreakaway}, by.at)
		return errors.Join(err, windows.CloseHandle(guard))
	})
	if err != nil {
		return res, err
	}
	var told error
	if f.Started != nil {
		told = f.Started(id)
	}
	done := make(chan error, 1)
	go func() {
		// The leader's exit, 0 or not, is its Code, no failure: only a wait that fails is one.
		state, err := l.Wait()
		cmd.ProcessState = state
		done <- err
	}()
	var cut, ended, reaped error
	select {
	case reaped = <-done:
	case <-ctx.Done():
		cut = context.Cause(ctx)
		_, ended = endTreeID(id, 0)
		_, wait := f.left()
		select {
		case reaped = <-done:
		case <-time.After(max(wait, endSettle)):
			// The job could not be ended: the program is left to the wait's goroutine, which reaps it.
			res.Left, res.Held = true, []HeldProcess{{Pid: l.Pid(), Parent: os.Getpid()}}
			return res, errors.Join(fmt.Errorf("proc: the run's context ended: %w", cut), told, ended, errForeUnended)
		}
	}
	_, wait := f.left()
	left, endErr := foreRest(ctx, id, job, wait, cut != nil && ended == nil, foreWatch{live: liveOf(job), ended: hasEnded})
	return foreEnded(cmd, left, cut, errors.Join(told, ended, reaped, endErr))
}

// foreRest ends what tree id, whose job is job, still holds once its leader has exited, and says
// whether it held a process then, which it is given up to wait to end by itself (foreDrain). killed
// is whether the context's end had ended the tree: the job is then waited for until its count of
// active processes gives none (emptiedBy), before what it holds is read, so a process only late to exit
// is not left. A process left is ended here, and waited for until it has ended (endJobTree) and the
// job counts none. These waits, not foreDrain's, share one endSettle: a wait that took it all leaves
// the next none, and the kill is sent and what is alive read after it all the same. A process still
// there then, as one stuck in its exit, is left, with endJobTree's error.
func foreRest(ctx context.Context, id TreeID, job windows.Handle, wait time.Duration, killed bool, by foreWatch) (left bool, err error) {
	settle := endSettle
	if killed {
		began := time.Now()
		emptiedBy(by.live, began.Add(settle))
		settle = max(0, settle-time.Since(began))
	}
	left = foreDrain(ctx, job, wait)
	deadline := time.Now().Add(settle)
	end, err := endJobTree(id, settle, by.ended)
	if errors.Is(err, errStale) {
		err = nil
	}
	left = left || len(end.Signalled)+len(end.Alive) > 0
	if left && !killed && err == nil {
		emptiedBy(by.live, deadline)
	}
	return left, err
}

// foreWatch is how foreRest reads what it waits for: live the job's count of active processes, and
// ended whether the process a handle names has ended. A test of the package gives stand-ins.
type foreWatch struct {
	live  func() (int, error)
	ended func(windows.Handle) bool
}

// foreDrain says whether job holds a process once the leader has exited, and waits up to wait, or
// until ctx ends, for it to hold none, asking nothing of them: a program here can be sent nothing it
// can catch, so the wait is Left's alone.
func foreDrain(ctx context.Context, job windows.Handle, wait time.Duration) (held bool) {
	for deadline := time.Now().Add(wait); ; time.Sleep(10 * time.Millisecond) {
		if pids, err := listed(job); err != nil || len(pids) == 0 {
			return held
		}
		held = true
		if !time.Now().Before(deadline) || ctx.Err() != nil {
			return held
		}
	}
}

// foreSeams is what foreTree takes from a test of the package: at is detachWith's, nil in production
// code. Windows sends a tree no signal, and names it before its leader starts.
type foreSeams struct {
	at func(startStage, int)
}

// foreBy is the foreSeams Foreground uses.
func foreBy() foreSeams { return foreSeams{} }
