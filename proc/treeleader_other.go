//go:build !windows

package proc

import (
	"errors"
	"os"
	"sync"
	"syscall"
)

// leading is the *os.Process exec started, by which the leader is reaped, and its pid, to which a
// signal goes by signalPid through sender, syscall.Kill but in a row, as every signal the package
// sends on Unix does. ended is why no signal is sent any more, nil until the leader is reaped or
// released: os.ErrProcessDone once reaped, as an *os.Process answers then, and EINVAL once released.
// mu is held by each send for its check and its send, and by wait for its mark and its reap, so no
// signal goes out between the two, and the pid is the leader's while a sender holds it.
type leading struct {
	p      *os.Process
	sender func(pid int, sig syscall.Signal) error
	mu     sync.Mutex
	ended  error
}

// asLeader is the Leader of the process exec started.
func asLeader(p *os.Process) *Leader { return &Leader{leading{p: p, sender: syscall.Kill}} }

func (l *leading) pid() int { return l.p.Pid }

func (l *leading) kill() error { return l.send(os.Kill) }

// send sends sig to the leader's pid by signalPid, unless the leader was reaped or released. A pid
// the kernel no longer has is os.ErrProcessDone, as an *os.Process answers it.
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
	err := signalPid(l.sender, l.p.Pid, s)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

// wait waits for the leader to exit leaving it unreaped, by exited, then, under mu, marks it ended
// and reaps it, so a send is either before the reap, to a pid still the leader's, or refused. Where
// exited cannot wait so, it reaps and then marks, as an *os.Process does where the system gives it
// no such wait. A wait after the mark reaps nothing new: it gives p's own answer.
func (l *leading) wait() (*os.ProcessState, error) {
	l.mu.Lock()
	ended := l.ended
	l.mu.Unlock()
	if ended != nil {
		return l.p.Wait()
	}
	if exited(l.p.Pid) != nil {
		state, err := l.p.Wait()
		l.end(os.ErrProcessDone)
		return state, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ended == nil {
		l.ended = os.ErrProcessDone
	}
	return l.p.Wait()
}

// release releases p; a send after it is refused.
func (l *leading) release() error {
	l.end(syscall.EINVAL)
	return l.p.Release()
}

// end refuses every send from now on with why, unless one is refused already.
func (l *leading) end(why error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ended == nil {
		l.ended = why
	}
}
