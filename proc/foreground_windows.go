//go:build windows

package proc

import (
	"context"
	"errors"
	"fmt"
	"os/exec" //nolint:depguard // proc is the runner: a Foreground leader's exit is an exec.ExitError, no failure
	"syscall"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the tree's Job Object is made and closed by x/sys alone
)

// errForeHere is a Fore with a Forward, a Left or a Grace here: Windows sends a tree nothing it can
// catch, so each would be no time given.
var errForeHere = notHeld{fmt.Errorf("%w: Forward, Left or Grace is set, and this system sends a tree nothing it can catch: %w", ErrRefused, errors.ErrUnsupported)}

// foreHeld is errForeHere for a Fore with a Forward, a Left or a Grace, or nil.
func foreHeld(f Fore) error {
	if len(f.Forward) > 0 || f.Left > 0 || f.Grace > 0 {
		return errForeHere
	}
	return nil
}

// foreTree starts cmd, sharing this process's console and its process group, in a Job Object made
// for it under a name drawn at random, as Start does (admit), names its tree by that name, and runs
// it to its end: the context's end ends the tree, and once the leader has exited what the tree
// holds is ended as EndTreeID ends it. This process holds the job open until then, so its name, the
// tree's id, outlives the leader.
func foreTree(ctx context.Context, f Fore, cmd *process, _ procFS) (res ForeResult, err error) {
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
		reaped = <-done
	}
	if exit := (*exec.ExitError)(nil); errors.As(reaped, &exit) {
		reaped = nil
	}
	end, endErr := endTreeID(id, 0)
	if errors.Is(endErr, errStale) {
		endErr = nil
	}
	return foreEnded(cmd, len(end.Signalled)+len(end.Alive) > 0, cut, errors.Join(told, ended, reaped, endErr))
}
