//go:build !windows

package proc

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
)

// leading is the *os.Process exec started, by which the leader is reaped, and its pid. fd is the
// leader's pidfd on Linux where its clone gave one that takes a signal (clonePidfd), nil otherwise;
// a signal goes by it through signalFD, and with no fd to the pid by signalPid through sender,
// syscall.Kill but in a row (sendTo). exitOf waits for the leader's exit leaving it unreaped, exited
// but in a row. ended is why no signal is sent any more, nil until the leader is reaped or released:
// os.ErrProcessDone once reaped, as an *os.Process answers then, and EINVAL once released; fd is
// closed as ended is set. mu is held by each send for its check and its send, and by wait for its
// mark and its reap, so no signal goes out between the two, and the pid is the leader's while a
// sender holds it. gone is Wait's error once the leader was found reaped elsewhere.
type leading struct {
	p      *os.Process
	fd     *os.File
	sender func(pid int, sig syscall.Signal) error
	exitOf func(pid int) error
	mu     sync.Mutex
	ended  error
	gone   error
}

// asLeader is the Leader of the process exec started, which sends by fd, its pidfd, where fd is not
// nil, and by its pid otherwise. A Leader dropped unreaped and unreleased leaves fd to the collector,
// which closes an *os.File.
func asLeader(p *os.Process, fd *os.File) *Leader {
	return &Leader{leading{p: p, fd: fd, sender: syscall.Kill, exitOf: exited}}
}

func (l *leading) pid() int { return l.p.Pid }

func (l *leading) kill() error { return l.send(os.Kill) }

// send sends sig to the leader by sendTo, unless the leader was reaped or released. A process the
// kernel no longer has is os.ErrProcessDone, as an *os.Process answers it.
func (l *leading) send(sig os.Signal) error {
	s, ok := sig.(syscall.Signal)
	if !ok {
		return errors.New("os: unsupported signal type")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ended != nil {
		return l.ended
	}
	err := l.sendTo(s)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

// wait waits for the leader to exit leaving it unreaped, by exitOf, then, under mu, marks it ended
// and reaps it, so a send is either before the reap, to a pid still the leader's, or refused. The
// reap under mu does not block, as the leader has exited. Where exitOf errs, that error is wait's,
// and the leader is left unreaped and unmarked, so a later wait may reap it and no send reaches a
// pid the kernel gave to another process. A leader reaped elsewhere is ended by lose, whichever
// call finds it: Linux's waitid in exitOf answers ECHILD for it, while a kqueue on macOS and the
// BSDs finds no process and reads it as exited, so there the reap after it, p's, answers ECHILD.
// Either way wait gives the one error lose gives. Only on a system with no such wait (exitWaits
// false, exited_other.go's) does wait reap and then mark, as an *os.Process does there. A wait
// after the mark reaps nothing new: it gives p's own answer.
func (l *leading) wait() (*os.ProcessState, error) {
	l.mu.Lock()
	ended, gone := l.ended, l.gone
	l.mu.Unlock()
	if gone != nil {
		return nil, gone
	}
	if ended != nil {
		return l.p.Wait()
	}
	if !exitWaits {
		state, err := l.p.Wait()
		if closeErr := l.end(os.ErrProcessDone); closeErr != nil {
			err = errors.Join(err, closeErr)
		}
		return state, err
	}
	err := l.exitOf(l.p.Pid)
	if errors.Is(err, syscall.ECHILD) {
		return nil, l.lose(err)
	}
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	closeErr := l.ending(os.ErrProcessDone)
	state, err := l.p.Wait()
	if errors.Is(err, syscall.ECHILD) {
		state, err = nil, l.lost(err)
	}
	if closeErr != nil {
		err = errors.Join(err, closeErr)
	}
	return state, err
}

// lose marks the leader ended, as a reap does, once its exit wait or its reap answers ECHILD: it was
// reaped elsewhere, by another wait in this process or with SIGCHLD ignored, and its pid may be
// another process's, so no send goes to it. Every Wait from then on gives the same error, which
// wraps err, and so syscall.ECHILD, on every Unix. A Wait that read ended as nil, while another Wait
// then marked and reaped the leader, comes here too, its exit wait or its reap answering ECHILD:
// it and every Wait after it say "reaped elsewhere" for a leader this Leader reaped, which
// Leader.Wait's doc names. ended is set already then, so no send goes out either way.
func (l *leading) lose(err error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lost(err)
}

// lost is lose with mu held. A failed close of the pidfd is joined to the error, which is still
// every later Wait's.
func (l *leading) lost(err error) error {
	closeErr := l.ending(os.ErrProcessDone)
	if l.gone == nil {
		l.gone = fmt.Errorf("the leader was reaped elsewhere, by another wait in this process or with SIGCHLD ignored: %w", err)
	}
	if closeErr != nil {
		return errors.Join(l.gone, closeErr)
	}
	return l.gone
}

// release releases p; a send after it is refused.
func (l *leading) release() error {
	return errors.Join(l.end(syscall.EINVAL), l.p.Release())
}

// end refuses every send from now on with why, unless one is refused already, and closes the pidfd.
func (l *leading) end(why error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ending(why)
}

// ending is end with mu held: it sets ended to why unless it is set, and closes fd, once, so no
// send goes by it after; the close's error, if any, is ending's.
func (l *leading) ending(why error) error {
	if l.ended == nil {
		l.ended = why
	}
	if l.fd == nil {
		return nil
	}
	err := l.fd.Close()
	l.fd = nil
	if err != nil {
		return fmt.Errorf("closing the leader's pidfd: %w", err)
	}
	return nil
}
