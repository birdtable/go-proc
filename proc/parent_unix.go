//go:build unix

package proc

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"syscall" //nolint:depguard // arch.ports.23: the reaper starts in a process group or a session of its own by SysProcAttr, and a tree's write end is a bare descriptor, neither of which package os gives
)

// reaperScript is the reaper of a run with EndWithParent: it reads the group's id, then waits for
// the word. A pipe that ends with no word is a caller that died, so it kills the group, and again
// until the kill fails, as it does once no process of the group is left, or one of exits not yet
// reaped on macOS, up to 100 kills: on macOS a process forked as the group's SIGKILL lands is not
// reached by it (again_darwin.go), and Run's own kill repeats for that too (signalled). Every kill
// and test is a builtin of the shell, which forks nothing. The word, or a pipe that ends before the
// group's id, kills nothing. The form is go-testkit v0.15.0's tree_unix.go, which go-proc cannot
// import.
const reaperScript = `read -r g || exit 0; read -r w && exit 0; n=0; while [ "$n" -lt 100 ] && kill -s KILL -- "-$g" 2>/dev/null; do n=$((n + 1)); done; exit 0`

// reaperArgv is the reaper's program and its arguments. A test of the package gives a run another
// (seams.reaper).
func reaperArgv() []string { return []string{"/bin/sh", "-c", reaperScript} }

// A lifeline is the reaper of a run or a detached tree with EndWithParent and the one write end of its
// pipe. The reaper is /bin/sh, in a process group of its own, so no kill of the run's group reaches it, in /
// with no environment, its stdin the pipe's read end. The caller holds the write end, close on
// exec, so no program it starts holds it. When the caller dies, by any signal, SIGKILL among them,
// the kernel closes the write end, the pipe ends with no word, and the reaper kills the run's group.
// On every end of the run's own the word is written once the leader has exited and before it is
// reaped, while the group's id is still the leader's, and the reaper exits. A detached tree's reaper is
// in a session of its own, as the tree is, so a terminal's hangup ends neither.
type lifeline struct {
	reaper *process
	word   wordEnd
}

// wordEnd is the write end of a lifeline's pipe: a run's *os.File, or a detached tree's heldEnd.
type wordEnd interface {
	io.StringWriter
	io.Closer
}

// heldEnd is a detached tree's write end, a bare descriptor. An *os.File is closed when it is
// collected, so a caller that dropped its Leader would have the reaper end the tree while the caller
// runs. This one is closed by Close and by this process's end alone.
type heldEnd int

// heldFrom is a heldEnd of the pipe w writes to, close on exec, with w closed.
func heldFrom(w *os.File) (heldEnd, error) {
	conn, err := w.SyscallConn()
	if err != nil {
		return 0, err //nolint:wrapcheck // newLifeline wraps it, and names the pipe
	}
	var fd int
	var dupErr error
	err = conn.Control(func(h uintptr) {
		// No fork of this process falls between the two, so no program it starts takes the copy.
		syscall.ForkLock.RLock()
		defer syscall.ForkLock.RUnlock()
		if fd, dupErr = syscall.Dup(int(h)); dupErr == nil {
			syscall.CloseOnExec(fd)
		}
	})
	if err = errors.Join(err, os.NewSyscallError("dup", dupErr)); err != nil {
		return 0, err
	}
	if err := w.Close(); err != nil {
		return 0, errors.Join(err, heldEnd(fd).Close())
	}
	return heldEnd(fd), nil
}

// WriteString writes s, which the pipe takes whole: it is far under what a pipe takes at once.
func (e heldEnd) WriteString(s string) (int, error) {
	for {
		n, err := syscall.Write(int(e), []byte(s))
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return max(n, 0), os.NewSyscallError("write", err)
	}
}

// Close closes the descriptor.
func (e heldEnd) Close() error {
	return os.NewSyscallError("close", syscall.Close(int(e))) //nolint:wrapcheck // it names the call, and each caller joins or wraps it
}

// newLifeline starts the reaper, argv, before the leader. A reaper that cannot start refuses the
// run or the tree, which starts nothing. detached is a tree's: a session of its own, and a heldEnd.
func newLifeline(argv []string, detached bool) (*lifeline, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("%w: making the pipe of EndWithParent's reaper, so nothing was started: %w", errRefused, err)
	}
	var word wordEnd = w
	if detached {
		held, err := heldFrom(w)
		if err != nil {
			return nil, errors.Join(fmt.Errorf("%w: keeping the pipe of EndWithParent's reaper, so nothing was started: %w", errRefused, err), r.Close(), w.Close())
		}
		word = held
	}
	reaper := &process{Path: argv[0], Args: argv, Stdin: r, Dir: "/", Env: []string{}, SysProcAttr: &syscall.SysProcAttr{Setpgid: !detached, Setsid: detached}}
	err = reaper.Start()
	// The reaper holds its own copy of the read end, and nothing here reads it.
	closed := r.Close()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("%w: starting EndWithParent's reaper %s, so nothing was started: %w", errRefused, argv[0], err), closed, word.Close())
	}
	if closed != nil {
		return nil, errors.Join(fmt.Errorf("%w: closing the read end of EndWithParent's reaper, so nothing was started: %w", errRefused, closed), word.Close(), reaper.Wait())
	}
	return &lifeline{reaper: reaper, word: word}, nil
}

// startFailed is err, the leader's failed start, with the reaper let go, as it has no group to
// kill. A start with no reaper, l nil, gives err alone.
func (l *lifeline) startFailed(err error) error {
	if l == nil {
		return err
	}
	return errors.Join(err, l.release(false))
}

// give hands the reaper the group it kills if the caller dies: pgid, the started leader's pid. A nil
// lifeline has no reaper to hand it to.
func (l *lifeline) give(pgid int) error {
	if l == nil {
		return nil
	}
	if _, err := l.word.WriteString(strconv.Itoa(pgid) + "\n"); err != nil {
		return fmt.Errorf("proc: giving EndWithParent's reaper the process group %d, so what was started is ended: %w", pgid, err)
	}
	return nil
}

// release ends the pipe, with the word when said, and waits for the reaper. A nil lifeline, a start
// without EndWithParent, does nothing, as does every call after the first.
func (l *lifeline) release(say bool) error {
	if l == nil || l.word == nil {
		return nil
	}
	var err error
	if say {
		_, err = l.word.WriteString("\n")
	}
	err = errors.Join(err, l.word.Close())
	l.word = nil
	if werr := l.reaper.Wait(); werr != nil {
		err = errors.Join(err, werr)
	}
	if err != nil {
		return fmt.Errorf("proc: EndWithParent's reaper: %w", err)
	}
	return nil
}
