//go:build windows

package proc

import (
	"errors"
	"os"
	"runtime"
	"sync"
	"syscall"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the leader's handle is ended and closed by the calls x/sys makes
)

// leading is the leader's handle h, which CreateProcess returned with every right to the process,
// and p, the *os.Process os.FindProcess opened by its pid while h kept the pid its own. p waits on
// the process and reads its exit, as exec's Wait would, and h ends it. h is closed by closer once p
// has reaped the process or been released, as os's own handle is, and from then Kill answers
// EINVAL, as an *os.Process's does there. A Leader collected with h open closes it by its cleanup,
// as an *os.Process closes its own; closing h stops the cleanup, so h is closed once. mu keeps h
// from closing while Kill ends the process by it. letGo, of a tree with EndWithParent, lets go the job
// that ends the tree with this process, and is nil once called and where nothing holds it: wait calls
// it, and release and the cleanup never do. id is the pid the leader was started with, which pid gives
// whatever a Release leaves in p.
type leading struct {
	p       *os.Process
	id      int
	mu      sync.Mutex
	h       windows.Handle // 0 once closed
	closer  func(windows.Handle) error
	cleanup runtime.Cleanup
	letGo   func() error
}

// newLeader is the Leader of the process p, whose handle CreateProcess returned as h, closed by
// closer, windows.CloseHandle but in a row. The cleanup closes h by closer alone, and holds nothing
// of the Leader, so the Leader can be collected.
func newLeader(p *os.Process, h windows.Handle, closer func(windows.Handle) error) *Leader {
	l := &Leader{leading{p: p, id: p.Pid, h: h, closer: closer}}
	l.cleanup = runtime.AddCleanup(l, func(h windows.Handle) { _ = closer(h) }, h) //nolint:errcheck // a collected Leader has no caller to give the close's error to, as os's own cleanup has none
	return l
}

func (l *leading) pid() int { return l.id }

// kill ends the process by h, with exit code 1, as an *os.Process's Kill does by its own handle.
func (l *leading) kill() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.h == 0 {
		return syscall.EINVAL // reaped or released, as os answers then
	}
	return os.NewSyscallError("TerminateProcess", windows.TerminateProcess(l.h, 1))
}

func (l *leading) send(sig os.Signal) error {
	if sig == os.Kill {
		return l.kill()
	}
	return l.p.Signal(sig) // EWINDOWS, or os's answer for a Process reaped or released
}

// wait reaps the process by p, and once it is reaped lets go what holds a tree with EndWithParent and
// closes h. A wait that fails lets go nothing, and leaves h open, for release or the cleanup.
func (l *leading) wait() (*os.ProcessState, error) {
	state, err := l.p.Wait()
	if err == nil {
		err = errors.Join(l.lettingGo(), l.closeHandle())
	}
	return state, err
}

// lettingGo calls letGo, once.
func (l *leading) lettingGo() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	letGo := l.letGo
	l.letGo = nil
	if letGo == nil {
		return nil
	}
	return letGo()
}

// release releases p and closes h.
func (l *leading) release() error { return errors.Join(l.p.Release(), l.closeHandle()) }

// withHandle calls f with h, which stays open until f returns. Once h is closed, f is not called
// and the answer is EINVAL, as Kill's is.
func (l *leading) withHandle(f func(windows.Handle)) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.h == 0 {
		return syscall.EINVAL
	}
	f(l.h)
	return nil
}

// closeHandle closes h, once, and stops the cleanup that would close it again.
func (l *leading) closeHandle() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.h == 0 {
		return nil
	}
	l.cleanup.Stop()
	err := l.closer(l.h)
	l.h = 0
	return err
}
