//go:build windows

package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec" //nolint:depguard // proc is the runner: a Foreground leader's exit is an exec.ExitError, no failure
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
// tree's id, outlives the leader.
func foreTree(ctx context.Context, f Fore, cmd *process, _ procFS, _ func(int, syscall.Signal) error) (res ForeResult, err error) {
	res = ForeResult{Code: -1}
	name := jobName()
	job, err := createJob(name)
	if err != nil {
		return res, err
	}
	defer func() { err = errors.Join(err, windows.CloseHandle(job)) }()
	cmd.SysProcAttr = &syscall.SysProcAttr{}
	guard, err := killingJob("leader's guard job")
	if err == nil {
		err = errors.Join(admit(guard, job, cmd, nil), windows.CloseHandle(guard))
	}
	if err != nil {
		return res, err
	}
	id := TreeID(name)
	var told error
	if f.Started != nil {
		told = f.Started(id)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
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
			res.Left, res.Held = true, []HeldProcess{{Pid: cmd.Process.Pid, Parent: os.Getpid()}}
			return res, errors.Join(fmt.Errorf("proc: the run's context ended: %w", cut), told, ended, errForeUnended)
		}
	}
	if exit := (*exec.ExitError)(nil); errors.As(reaped, &exit) {
		reaped = nil
	}
	_, wait := f.left()
	held := foreDrain(ctx, job, wait)
	end, endErr := endTreeID(id, 0)
	if errors.Is(endErr, errStale) {
		endErr = nil
	}
	return foreEnded(cmd, held || len(end.Signalled)+len(end.Alive) > 0, cut, errors.Join(told, ended, reaped, endErr))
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

// foreKill is nil: Windows sends a tree no signal.
func foreKill() func(int, syscall.Signal) error { return nil }
