//go:build unix

package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec" //nolint:depguard // proc is the runner: a Foreground leader's exit is an exec.ExitError, no failure
	"os/signal"
	"syscall"
	"time"
)

// foreHeld is why f is refused here, or nil: a Forward signal that is not a Unix one, or one no
// process catches.
func foreHeld(f Fore) error {
	for _, s := range f.Forward {
		if sig, ok := s.(syscall.Signal); !ok || sig == 0 || sig == syscall.SIGKILL || sig == syscall.SIGSTOP {
			return errForeSignal
		}
	}
	return nil
}

// foreTree starts cmd as the leader of a process group of its own in this session, names its tree as
// Start does, below the checked proc mount, and runs it to its end: until the leader has exited,
// each Forward signal is passed on to the group and the context's end ends the tree; then what the
// tree holds is ended as Left says, and only then is the leader reaped. A leader that cannot be
// named is killed with its group and reaped, as Start's is.
func foreTree(ctx context.Context, f Fore, cmd *process, proc procFS) (res ForeResult, err error) {
	res = ForeResult{Code: -1}
	root, err := procOwn(proc)
	if err != nil {
		return res, err
	}
	defer func() { err = errors.Join(err, root.close()) }()
	here, err := place(root)
	if err != nil {
		return res, err
	}
	sigs := make(chan os.Signal, 16)
	if forward := forwardOf(f.Forward); len(forward) > 0 {
		signal.Notify(sigs, forward...)
		defer signal.Stop(sigs)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return res, err
	}
	pid := cmd.Process.Pid
	pgid, born, err := leader(root, pid)
	id, err := named(pid, pgid, born, here, err)
	if err != nil {
		return res, errors.Join(err, gone(signalGroup(syscall.Kill, func() {}, pid, syscall.SIGKILL, killAgain, nil)), killedAlone(pid), cmd.Wait())
	}
	var told error
	if f.Started != nil {
		told = f.Started(id)
	}
	cut, waited := foreWait(ctx, f, root, pid, born, sigs)
	ask, wait := f.left()
	end, endErr := foreEnd(root, pid, born, ask, wait, func() bool { return ctx.Err() != nil })
	signal.Stop(sigs)
	reaped := cmd.Wait()
	if exit := (*exec.ExitError)(nil); errors.As(reaped, &exit) {
		reaped = nil
	}
	return foreEnded(cmd, len(end.Signalled)+len(end.Alive) > 0, cut, errors.Join(told, waited, endErr, reaped))
}

// foreWait waits until the leader pid, born at born, has exited, and leaves it unreaped. Each signal
// sigs carries is passed on to its group, which then holds the leader at least, so its pid is the
// group's; a group gone, or out of reach (EPERM), is no error. Once ctx ends the tree is ended as
// Grace says (foreEnd), and cut is ctx's cause.
func foreWait(ctx context.Context, f Fore, r procRoot, pid int, born uint64, sigs <-chan os.Signal) (cut, err error) {
	done := make(chan error, 1)
	go func() { done <- exited(pid) }()
	ending := ctx.Done()
	for {
		select {
		case s := <-sigs:
			sig, _ := s.(syscall.Signal) //nolint:errcheck // foreHeld let through syscall.Signal alone
			if e := signalPid(syscall.Kill, -pid, sig); e != nil && !errors.Is(e, syscall.ESRCH) && !errors.Is(e, syscall.EPERM) {
				err = errors.Join(err, e)
			}
		case e := <-done:
			return cut, errors.Join(err, e)
		case <-ending:
			ending, cut = nil, context.Cause(ctx)
			_, e := foreEnd(r, pid, born, f.Grace > 0, f.Grace, nil)
			err = errors.Join(err, e)
		}
	}
}

// foreEnd ends the tree under pid, born at born, with its group, as EndTreeID's end does: one
// SIGTERM where term is set, a wait of up to grace for the tree to exit, then SIGKILL and a wait of
// up to endSettle. A leader that has exited, unreaped, is in the tree, so its descendants and its
// group's are, and is sent nothing. cut, where not nil, ends the wait after the SIGTERM once it says
// so, and the kill comes at once.
func foreEnd(r procRoot, pid int, born uint64, term bool, grace time.Duration, cut func() bool) (TreeEnd, error) {
	s := unixSteps(r, pid, born, true)
	if cut != nil {
		killing, end, now := false, s.end, s.now
		s.end = func(p int, b uint64, term bool) (bool, error) {
			killing = killing || !term
			return end(p, b, term)
		}
		s.now = func() time.Time {
			if !killing && cut() {
				return now().Add(1 << 62)
			}
			return now()
		}
	}
	return endAll(s, func(tab map[int]tabEntry) map[int]uint64 { return treeOf(tab, pid, born, true, false) },
		endPlan{what: fmt.Sprintf("the tree under %d", pid), term: term, self: os.Getpid(), grace: grace, settle: endSettle})
}

// forwardOf is the signals a Forward of forward passes on: where it is nil, the default set, SIGINT,
// SIGQUIT, SIGHUP and SIGTERM, less each this process ignores now, as nohup or a shell's background
// job starts it, read before any Notify, since a Notify would end the ignore and the tree would
// start without it; else forward itself, none where it is empty.
func forwardOf(forward []os.Signal) []os.Signal {
	if forward != nil {
		return forward
	}
	var out []os.Signal
	for _, s := range []os.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGHUP, syscall.SIGTERM} {
		if !signal.Ignored(s) {
			out = append(out, s)
		}
	}
	return out
}
