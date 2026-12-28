//go:build unix

package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec" //nolint:depguard // proc is the runner: a Foreground leader's exit is an exec.ExitError, no failure
	"os/signal"
	"slices"
	"strings"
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
// Start does, below the checked proc mount, and runs it to its end: until Foreground returns, each
// Forward signal is passed on, to the group while the leader runs and to each process of the tree
// during the Left wait, and the context's end ends the tree; once the leader has exited, what the
// tree holds is ended as Left says, and only then is the leader reaped. A leader that cannot be named
// is killed with its group and reaped, as Start's is (unnamedEnd). One the context's end does not end within
// Grace and the larger of Left and five seconds is left to a goroutine that reaps it, and is in Held.
// by sends each signal.
func foreTree(ctx context.Context, f Fore, cmd *process, env []string, proc procFS, by foreSeams) (res ForeResult, err error) {
	res = ForeResult{Code: -1}
	root, err := procOwn(proc)
	if err != nil {
		return res, notStarted(err)
	}
	defer func() { err = errors.Join(err, root.close()) }()
	here, err := place(root)
	if err != nil {
		return res, notStarted(err)
	}
	sigs := make(chan os.Signal, 16)
	if forward := forwardOf(f.Forward); len(forward) > 0 {
		signal.Notify(sigs, forward...)
		defer signal.Stop(sigs)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	check, err := startAt(cmd, f.Priority, env, func() error { return startFault(cmd, cmd.Start()) })
	if err != nil {
		return res, notStarted(err)
	}
	pid := cmd.Process.Pid
	if by.began != nil {
		by.began(pid)
	}
	pgid, born, err := leader(root, pid)
	id, err := named(pid, pgid, born, here, err)
	// A shim's report (startAt) ends the run as a tree that could not be named does: its group is
	// killed before its leader is reaped. The ctx's end cuts the wait for that report: the run is then the
	// ctx's to end (foreWait), and its reason the result's, whatever the shim reported, as in Run.
	unstarted := check(ctx.Done())
	cutStart := err == nil && unstarted != nil && ctx.Err() != nil
	if err = errors.Join(err, unstarted); err != nil && !cutStart {
		return res, errors.Join(err, by.end.end(cmd, nil, func() error { return nil }))
	}
	var told error
	if !cutStart {
		given(id)
		if f.Started != nil {
			told = f.Started(id)
		}
	}
	ask, wait := f.left()
	t := foreRef{r: root, pid: pid, born: born, kill: by.end.signal, ask: by.end.ask, missed: &endMissed{}}
	cut, waited, ended := foreWait(ctx, f.Grace, wait, t, sigs)
	if cutStart && cut == nil { // the shim's exit was seen first
		cut = context.Cause(ctx)
	}
	if !ended {
		go func() { _ = cmd.Wait() }() //nolint:errcheck // the program this process may not end is reaped when it exits; Foreground has returned
		res.Left, res.Held = true, []HeldProcess{{Pid: pid, Parent: os.Getpid()}}
		return res, errors.Join(fmt.Errorf("proc: the run's context ended: %w", cut), told, waited, errForeUnended)
	}
	relayed := foreRelay(sigs, t)
	end, endErr := t.end(ask, wait, endSettle, func() bool { return ctx.Err() != nil })
	relayErr := relayed()
	signal.Stop(sigs)
	reaped := cmd.Wait()
	if exit := (*exec.ExitError)(nil); errors.As(reaped, &exit) {
		reaped = nil
	}
	return foreEnded(cmd, len(end.Signalled)+len(end.Alive) > 0, cut, errors.Join(told, waited, endErr, relayErr, reaped))
}

// foreRef names a Foreground tree: the proc mount its processes are read below, its leader's pid and
// start time, what sends each signal, what says whether the leader is still this process's child,
// read, unixStepsBy's stand-in in a test of the package, table, such a test's stand-in for an end's read
// of all processes, nil elsewhere, and missed, what the last end could not read, which the next one asks
// too: foreWait's ends, and then the Left end.
type foreRef struct {
	r      procRoot
	pid    int
	born   uint64
	kill   func(int, syscall.Signal) error
	ask    func(int) (bool, error)
	read   entryRead
	table  func() (map[int]tabEntry, error)
	missed *endMissed
}

// foreWait waits until the leader pid, born at born, has exited, and leaves it unreaped. Each signal
// sigs carries is passed on to its group (foreRef.pass). Once ctx ends the tree is ended as
// grace says (foreRef.end), cut is ctx's cause, and the leader is waited for no longer than grace and
// the larger of wait and endSettle more: ended is false for one still running then, which this process may not end.
// An end that could not read a process, the leader or one of its tree, or list them all, is made again
// until it can or the leader has exited, within that same bound, with the SIGTERM only while grace
// lasts. The failed read of such a process is err's only at the bound: after an exit the Left end asks
// it once more (foreRef.missed). Why an end was refused is err's where it was the last. The last failed read
// of all processes by one that was not refused stays err's, though a later end reads whole: a process it
// missed may have lost its parent since, and no read finds it then. An end's other errors are err's, each
// once, but for a process killed and not yet gone.
func foreWait(ctx context.Context, grace, wait time.Duration, t foreRef, sigs <-chan os.Signal) (cut, err error, ended bool) {
	done := make(chan error, 1)
	go func() { done <- exited(t.pid) }()
	ending := ctx.Done()
	var bound, again <-chan time.Time
	var due time.Time
	var unread, reads error
	end := func() {
		// No settle here: the select waits for the leader's exit, bounded, and a process just killed
		// that has not yet exited is no error; the Left end after it kills and settles again.
		left := max(time.Until(due), 0)
		_, e := t.end(left > 0, left, 0, nil)
		again, unread = nil, nil
		if t.missed.reads != nil {
			reads = t.missed.reads
		}
		rest := t.missed.rest
		switch {
		case errors.Is(e, errUnread):
			again, unread = time.After(100*killPause), t.missed.err
		case !errors.Is(e, errTreeLives):
			rest = e
		}
		if rest != nil && (err == nil || !strings.Contains(err.Error(), rest.Error())) {
			err = errors.Join(err, rest)
		}
	}
	for {
		select {
		case s := <-sigs:
			sig, _ := s.(syscall.Signal) //nolint:errcheck // foreHeld let through syscall.Signal alone
			err = errors.Join(err, t.pass(sig))
		case e := <-done:
			if len(t.missed.tree) > 0 {
				unread = nil
			}
			return cut, errors.Join(err, reads, unread, e), true
		case <-ending:
			ending, cut = nil, context.Cause(ctx)
			// A floor of endSettle: with Grace 0 and a negative Left the program just killed still has
			// the kill's time to exit before it is taken for one this process may not end.
			timer := time.NewTimer(grace + max(wait, endSettle))
			defer timer.Stop()
			bound, due = timer.C, time.Now().Add(grace)
			end()
		case <-again:
			end()
		case <-bound:
			return cut, errors.Join(err, reads, unread), false
		}
	}
}

// pass sends sig to the leader's group by kill, once ask says the leader is still this process's
// unreaped child, so its pid is the group's: where this process ignores SIGCHLD the kernel reaps it as it
// exits. A no sends nothing and is no error, as the wait for the exit then answers; an ask that fails
// sends nothing and is one. A group gone, or out of reach (EPERM), is no error.
func (t foreRef) pass(sig syscall.Signal) error {
	if is, err := t.ask(t.pid); err != nil || !is {
		return err
	}
	if err := signalPid(t.kill, -t.pid, sig); err != nil && !errors.Is(err, syscall.ESRCH) && !errors.Is(err, syscall.EPERM) {
		return err
	}
	return nil
}

// foreRelay passes on, until the returned func is called, each signal sigs carries to every process
// of the tree under pid that is still there, each by kill while its start time reads as the read gave
// it, and the func gives how that went: the Left wait's signals, which reach no leader.
func foreRelay(sigs <-chan os.Signal, t foreRef) func() error {
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() {
		var errs []error
		for {
			select {
			case s := <-sigs:
				sig, _ := s.(syscall.Signal) //nolint:errcheck // foreHeld let through syscall.Signal alone
				errs = append(errs, t.send(sig))
			case <-stop:
				done <- errors.Join(errs...)
				return
			}
		}
	}()
	return func() error { close(stop); return <-done }
}

// send sends sig to each process of the tree t names that is still there (foreRelay). One that could
// not be read is sent nothing, once and for all, and its read's failure is an error: a signal passed
// on late is another signal.
func (t foreRef) send(sig syscall.Signal) error {
	s := unixStepsBy(t.r, t.pid, t.born, true, t.kill, t.read)
	tab, err := s.table()
	errs := []error{err}
	for p, b := range treeOf(tab, t.pid, t.born, true, false) {
		if is, err := s.alive(p, b); !is || err != nil {
			errs = append(errs, err)
			continue
		}
		if e := signalPid(t.kill, p, sig); e != nil && !errors.Is(e, syscall.ESRCH) && !errors.Is(e, syscall.EPERM) {
			errs = append(errs, e)
		}
	}
	return errors.Join(errs...)
}

// end ends the tree t names, under its leader, with its group, as EndTreeID's end does, each signal
// by kill: one SIGTERM where term is set, a wait of up to grace for the tree to exit, then SIGKILL and
// a wait of up to settle. A leader that has exited, unreaped, is in the tree, so its descendants
// and its group's are, and is sent nothing. cut, where not nil, ends the wait after the SIGTERM
// whenever it says so, before the wait or during it, and the kill comes at once: the wait reads no
// process as alive once cut holds. A first read that could not read every process is gone on with: the
// caller is the leader's parent, so it is not in the tree. A leader no such read held is in Alive: what
// its tree still holds is not known.
func (t foreRef) end(term bool, grace, settle time.Duration, cut func() bool) (TreeEnd, error) {
	s := unixStepsBy(t.r, t.pid, t.born, true, t.kill, t.read)
	if t.table != nil {
		s.table = t.table
	}
	if cut != nil {
		killing, end, alive := false, s.end, s.alive
		s.end = func(p int, b uint64, term bool) (bool, error) {
			killing = killing || !term
			return end(p, b, term)
		}
		s.alive = func(p int, b uint64) (bool, error) {
			if !killing && cut() {
				return false, nil
			}
			return alive(p, b)
		}
	}
	held := false
	end, err := endAll(s, func(tab map[int]tabEntry) map[int]uint64 {
		tree := treeOf(tab, t.pid, t.born, true, false)
		held = len(tree) > 0
		return tree
	}, endPlan{what: fmt.Sprintf("the tree under %d", t.pid), term: term, part: true, self: os.Getpid(), grace: grace, settle: settle, missed: t.missed})
	if root := (TreeProcess{Pid: t.pid, Born: t.born}); !held && errors.Is(err, errUnread) && !slices.Contains(end.Alive, root) {
		end.Alive = append(end.Alive, root)
	}
	return end, err
}

// forwardOf is the signals a Forward of forward passes on: where it is nil, the default set,
// foreSignals, less each this process ignores now, as nohup or a shell's background job starts it,
// read before any Notify, since a Notify would end the ignore and the tree would start without it;
// else forward itself, none where it is empty.
func forwardOf(forward []os.Signal) []os.Signal {
	if forward != nil {
		return forward
	}
	return heeded(foreSignals())
}

// foreSignals is Foreground's default Forward: StopContext's signals, SIGINT, SIGTERM and SIGHUP,
// and SIGQUIT, the terminal's Ctrl+\.
func foreSignals() []os.Signal { return append(stopSignals(), syscall.SIGQUIT) }

// foreSeams is what foreTree takes from a test of the package: end is what sends each signal, what is
// asked before one is passed on to the leader's group, and how a leader that cannot be named is ended; and began, nil for no hook, is handed the leader's pid once
// it has started and before it is named.
type foreSeams struct {
	end   unnamedEnd
	began func(leader int)
}

// foreBy is the foreSeams Foreground uses.
func foreBy() foreSeams { return foreSeams{end: endsUnnamed()} }
