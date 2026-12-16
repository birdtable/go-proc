package proc

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"sync"
)

// ErrReused is a pid watched that names another process than the one meant: its start differs from
// the one AddBorn was given, or from the one Add read before it watched the pid. The process meant
// has ended, as no pid is given again while its process lives, but when it ended is not known, so it
// is never reported as an exit.
var ErrReused = errors.New("proc: the pid names another process than the one watched")

// errReused is what each Exit of a pid given again wraps: the value ErrReused was given here, so a value a
// caller or a dependency stores in ErrReused later changes what a match finds and never what add reads.
var errReused = ErrReused

// Exit is the end of one process an ExitWatcher watched, one for each pid Add or AddBorn took.
type Exit struct {
	// PID is the pid watched.
	PID int
	// Born is the start the watch held the process by: the one AddBorn was given, or the one Add
	// read. It is AddBorn's, or the zero Born, where no process had the pid.
	Born Born
	// Err is nil where the process watched exited, whether before the watch began or after.
	// Otherwise it wraps ErrNoProcess, where no process had the pid when it was added (one that
	// never ran, one that ended and was reaped, or a pid below 1 or above math.MaxInt32), or
	// ErrReused, where the pid named another process than the one meant. On Windows a process that
	// has exited when it is added is one no process has, as StartOf reads it, though a handle of it
	// keeps it open. On Linux, below a /proc mounted with hidepid, a process of another user, or
	// one whose stat is refused, is one no process has, as Table leaves it out.
	Err error
}

// ExitWatcher watches a set of processes for their exits, by the system's own notice of a process's
// end, with no polling loop: a kqueue's EVFILT_PROC and NOTE_EXIT on macOS, one epoll set of pidfds
// on Linux, and a wait on process handles on Windows. While no process watched exits, it runs
// nothing. It reaps nothing, so a child of the caller that it reports is still the caller's to wait
// for. It ends at the end of the context WatchExits took.
type ExitWatcher struct {
	k     exitKernel
	out   chan Exit
	start func(int) (Born, error) // StartOf; a test of the package stands in for it
	// execWindow is whether a pid read as none still answers, once an exec in it is through: on
	// macOS, execWindow's kill of 0; false elsewhere. A test of the package stands in for it.
	execWindow func(int) bool

	mu      sync.Mutex
	watched map[int]Born // each pid the kernel watches and whose Exit is not yet queued
	queue   []Exit       // each Exit not yet received from Exits
	ready   chan struct{}
	ended   bool
	err     error // why the watcher ended, set before out is closed
}

// exitKernel is one system's watch of processes for their exits. add, remove and wait may run
// at once, from different goroutines; wake makes a wait that runs, or the next, give woken.
type exitKernel interface {
	// add watches the process pid has; gone is true, with nil, where no process has it now.
	add(pid int) (gone bool, err error)
	// remove ends the watch of pid, which add took.
	remove(pid int) error
	// wait blocks until a process watched exits, giving each pid that did, whose watch ends, or
	// until wake, giving woken.
	wait() (pids []int, woken bool, err error)
	wake() error
	close() error
}

// WatchExits starts a watcher of no process; Add and AddBorn give it processes to watch, and Exits
// gives one Exit for each. It ends at ctx's end: Exits is closed, an Exit not received by then is
// dropped, and Err gives ctx's cause. A failure of the system's wait ends it too, which Err gives.
//
// A system with no notice of a process's end that WatchExits reads, or one where StartOf does not
// read this process's own start, is refused with an error that wraps errors.ErrUnsupported: so are
// the BSDs other than macOS; Linux where the kernel or a filter refuses pidfd_open (before Linux 5.3,
// or under a filter that answers EPERM); and Linux where /proc gives no boot and namespaces to read
// a start in, as below a /proc mounted with subset=pid, or one whose boot_id a container's manager
// binds over. A ctx already ended is refused with its cause.
func WatchExits(ctx context.Context) (*ExitWatcher, error) {
	if ctx.Err() != nil {
		return nil, fmt.Errorf("proc: WatchExits: %w", context.Cause(ctx))
	}
	if _, err := StartOf(os.Getpid()); err != nil {
		return nil, fmt.Errorf("proc: WatchExits: this process's own start, to tell a pid given again: %w: %w", err, errors.ErrUnsupported)
	}
	k, err := newExitKernel()
	if err != nil {
		return nil, err
	}
	w := &ExitWatcher{k: k, out: make(chan Exit), watched: map[int]Born{}, ready: make(chan struct{}, 1), start: StartOf, execWindow: execWindow}
	waited := make(chan error, 1)
	go func() { waited <- w.waitExits() }()
	go w.deliver(ctx, waited)
	return w, nil
}

// Exits gives one Exit for each pid Add or AddBorn took, in the order they were known: one for a pid
// whose state was known at the add (gone, reused or exited) as the add returns, and one for each other
// as its process exits. It is closed once the watcher has ended.
func (w *ExitWatcher) Exits() <-chan Exit { return w.out }

// Err is why the watcher ended: ctx's cause, or the failure of the system's wait; nil while it runs.
func (w *ExitWatcher) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

// Add watches the process that has pid now, held by the start StartOf reads of it before the watch
// begins and again after, so a pid given again between the two is an Exit wrapping ErrReused, never
// an exit. A pid no process has is an Exit wrapping ErrNoProcess, at once; a process that exits
// between the two reads is an exit, at once. On Linux, below a /proc mounted with hidepid, a process
// of another user, or one whose stat is refused, is one no process has, as Table leaves it out.
//
// Add refuses, watching nothing and queueing no Exit: a watcher that has ended; a pid it watches
// already, whose Exit is not yet queued; a start StartOf cannot read for a reason other than that no
// process has the pid, as Windows will not open a protected process; a pid naming a thread and no
// process, as Linux gives each thread an id; on macOS, a pid that answers a kill and is still read
// as none once its exec is through; and a watch the system refuses, as at Linux's open file limit.
// An exec finishing on macOS leaves a process for a moment unknown to the kqueue: a pid it does not
// find that answers a kill is added once more, and a second miss is an exit, as a zombie answers.
func (w *ExitWatcher) Add(pid int) error { return w.add(pid, Born{}, false) }

// AddBorn is Add of the process pid that started at born, as StartOf read it earlier: where the pid
// names a process with another start now, or none, the Exit wraps ErrReused, or ErrNoProcess, at
// once, since the process meant has ended at a time not known. The zero Born is no start and names
// no process, so AddBorn refuses it, as Add refuses.
func (w *ExitWatcher) AddBorn(pid int, born Born) error { return w.add(pid, born, true) }

// add is Add, and AddBorn where given is true, of want.
func (w *ExitWatcher) add(pid int, want Born, given bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch _, watched := w.watched[pid]; {
	case w.ended:
		return fmt.Errorf("proc: the exit watcher has ended: %w", w.err)
	case watched:
		return fmt.Errorf("proc: process %d is watched already", pid)
	case given && want == (Born{}):
		return fmt.Errorf("proc: AddBorn of process %d with the zero Born, which is no start and names no process", pid)
	case pid < 1 || pid > math.MaxInt32:
		w.push(Exit{PID: pid, Born: want, Err: fmt.Errorf("proc: process %d: %w", pid, errNoProcess)})
		return nil
	}
	born, err := w.startNow(pid)
	switch {
	case errors.Is(err, errNoProcess):
		w.push(Exit{PID: pid, Born: want, Err: fmt.Errorf("proc: process %d: %w", pid, errNoProcess)})
		return nil
	case err != nil:
		return fmt.Errorf("proc: the start of process %d, to watch it: %w", pid, err)
	case given && !born.Equal(want):
		w.push(Exit{PID: pid, Born: want, Err: reused(pid)})
		return nil
	}
	gone, err := w.k.add(pid)
	if err == nil && gone && w.execWindow(pid) {
		// macOS: the kqueue finds no process whose exec is finishing, though it answers a kill, which
		// waits the exec out: the add is made once more, and a second miss is an exit (a zombie's).
		gone, err = w.k.add(pid)
	}
	switch {
	case errors.Is(err, errNoProcess):
		// Windows: the pid opened a process whose own pid is another, as OpenProcess takes a pid's
		// low two bits for none, so no process has this one.
		w.push(Exit{PID: pid, Born: want, Err: fmt.Errorf("proc: process %d: %w", pid, errNoProcess)})
		return nil
	case err != nil:
		return err
	case gone:
		// It had the pid at the read and has none now: only its end and reap removes it.
		w.push(Exit{PID: pid, Born: born})
		return nil
	}
	after, err := w.start(pid)
	switch {
	case err == nil && !after.Equal(born):
		w.push(Exit{PID: pid, Born: born, Err: reused(pid)})
		return w.k.remove(pid)
	case err != nil && !errors.Is(err, errNoProcess):
		return errors.Join(fmt.Errorf("proc: the start of process %d, to watch it: %w", pid, err), w.k.remove(pid))
	}
	// A read after the watch that finds no process is the one watched, ended and reaped since the
	// watch began, which the system's notice reports.
	w.watched[pid] = born
	return nil
}

// startNow is the start of the process pid has, as start reads it. On macOS a process whose exec is
// finishing is for a moment in no listing, though its pid answers a kill: where the read finds none
// and the pid answers, the kill having waited the exec out, it is read once more, and a pid that
// answers and is still read as none is an error, never errNoProcess.
func (w *ExitWatcher) startNow(pid int) (Born, error) {
	born, err := w.start(pid)
	if !errors.Is(err, errNoProcess) || !w.execWindow(pid) {
		return born, err
	}
	born, err = w.start(pid)
	if errors.Is(err, errNoProcess) {
		return Born{}, fmt.Errorf("process %d answers a kill and has no start to read, as for a moment while its exec finishes", pid)
	}
	return born, err
}

// reused is the error of an Exit whose pid named another process than the one watched.
func reused(pid int) error { return fmt.Errorf("proc: process %d: %w", pid, errReused) }

// push queues e for Exits, mu held.
func (w *ExitWatcher) push(e Exit) {
	w.queue = append(w.queue, e)
	select {
	case w.ready <- struct{}{}:
	default:
	}
}

// waitExits queues an Exit for each process watched that exits, until a wake or a failed wait.
func (w *ExitWatcher) waitExits() error {
	for {
		pids, woken, err := w.k.wait()
		if err != nil || woken {
			return err
		}
		w.mu.Lock()
		for _, pid := range pids {
			if born, ok := w.watched[pid]; ok {
				delete(w.watched, pid)
				w.push(Exit{PID: pid, Born: born})
			}
		}
		w.mu.Unlock()
	}
}

// deliver hands each Exit queued to Exits until ctx's end or the wait's failure (waited), then ends
// the watcher: wakes and waits out the wait, closes the system's watch, sets err and closes out.
func (w *ExitWatcher) deliver(ctx context.Context, waited <-chan error) {
	var err error
	waitDone := false
	for err == nil {
		w.mu.Lock()
		var next chan<- Exit
		var e Exit
		if len(w.queue) > 0 {
			next, e = w.out, w.queue[0]
		}
		w.mu.Unlock()
		select {
		case next <- e:
			w.mu.Lock()
			w.queue = w.queue[1:]
			w.mu.Unlock()
		case <-w.ready:
		case <-ctx.Done():
			err = context.Cause(ctx)
		case werr := <-waited:
			waitDone = true
			err = fmt.Errorf("proc: the exit watcher's wait: %w", werr)
			if werr == nil {
				err = errors.New("proc: the exit watcher's wait ended unasked")
			}
		}
	}
	w.mu.Lock()
	w.ended = true
	w.mu.Unlock()
	var wakeErr, waitErr error
	if !waitDone {
		// A wake that fails leaves the wait running. On Linux and macOS it is blocked on the system's
		// watch, which close then takes from under it: its goroutine ends with the error that gives,
		// sent to waited, unread. On Windows close waits for each group's wait, so a group whose
		// SetEvent failed holds close, and Exits stays open, until a process of that group exits.
		wakeErr = w.k.wake()
		if wakeErr == nil {
			if werr := <-waited; werr != nil {
				waitErr = fmt.Errorf("proc: the exit watcher's wait: %w", werr)
			}
		}
	}
	closeErr := w.k.close()
	w.mu.Lock()
	w.err = errors.Join(err, wakeErr, waitErr, closeErr)
	w.queue = nil
	w.mu.Unlock()
	close(w.out)
}
