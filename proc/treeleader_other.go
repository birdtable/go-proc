//go:build !windows

package proc

import (
	"errors"
	"os"
	"sync"
	"syscall"
)

// leading is the *os.Process exec started, by which the leader is waited on, and its pid, to which a
// signal goes by signalPid, as every signal the package sends on Unix does. ended is why no signal is
// sent any more, nil until the leader is reaped or released: os.ErrProcessDone once reaped, as an
// *os.Process answers then, and EINVAL once released. mu keeps a send from overlapping ended's change.
type leading struct {
	p     *os.Process
	mu    sync.Mutex
	ended error
}

// asLeader is the Leader of the process exec started.
func asLeader(p *os.Process) *Leader { return &Leader{leading{p: p}} }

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
	err := signalPid(syscall.Kill, l.p.Pid, s)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

// wait reaps the leader by p; a send after it is refused.
func (l *leading) wait() (*os.ProcessState, error) {
	state, err := l.p.Wait()
	l.end(os.ErrProcessDone)
	return state, err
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
