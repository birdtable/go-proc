package proc

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: the shim is killed by signalPid, which takes syscall's Kill and signal
	"time"
)

// lowHere is whether this system starts a PriorityLow run, and lowBySelf whether it does so through
// this binary: macOS keeps a nice per process, so the shim, a process of its own, lowers its own
// before it becomes the program (disclaimShim).
const (
	lowHere   = true
	lowBySelf = true
)

var (
	// errLowHelper is a shim that could not lower its nice, and so started nothing: the system's reason
	// follows it, where there is one.
	errLowHelper = notHeld{fmt.Errorf("%w: the shim that starts the program at PriorityLow could not lower its nice: %w", ErrRefused, errors.ErrUnsupported)}
	// errShimStart is a program the shim could not start: the system's error follows it.
	errShimStart = fmt.Errorf("%w: the shim could not start it", ErrRefused)
	// errShimEnded is an empty report: the shim said neither that it was ready nor why not.
	errShimEnded = fmt.Errorf("%w: the shim that starts it, this process's own binary, ended before it could start the program, as it does where that binary is set-user-id or set-group-id, where its file was replaced by another version since this process started, or where an init function of its own ended it first", ErrRefused)
	// errShimReport is a report that says nothing this package knows, or could not be read, so whether
	// the shim started the program is unknown: the start counts as failed, and the shim is killed.
	errShimReport = fmt.Errorf("%w: the shim that starts it gave no report that can be read", ErrRefused)
	// errShimCut is a start whose caller stopped waiting for the shim's report: it is no refusal.
	errShimCut = errors.New("proc: the run's context ended before the shim that starts the program had reported")
)

// ownNice is this process's nice, which a child is born with.
func ownNice() (int, error) {
	return syscall.Getpriority(syscall.PRIO_PROCESS, 0) //nolint:wrapcheck // resetFrom wraps it, and names the read
}

// A shim's report is shimReady alone, written last before it execs the program; or, for a step it could
// not take, that step and the system's errno, 0 where the step gave none, after shimReady where that
// was written: reportMax bytes at most, each a number, never text.
const (
	shimReady    byte = 'r'
	stepArgv     byte = 'a' // its argv is not one Run wrote
	stepEnv      byte = 'e' // its environment could not be read whole
	stepNice     byte = 'n' // its nice could not be lowered
	stepLimit    byte = 'l' // the open-file limit could not be put back
	stepDisclaim byte = 'd' // the disclaim could not be set, or with no errno, its function is missing
	stepStart    byte = 'x' // the program could not be started

	reportMax = 3
)

// shimReport is what a shim of the mode word that could not take step for err writes to its report:
// for an older version's word (oldMode), a line of text, as that version's shim wrote.
func shimReport(word string, step byte, err error) []byte {
	if oldMode(word) {
		return []byte("go-proc: the shim's start of the program failed: " + err.Error() + "\n")
	}
	var errno syscall.Errno
	errors.As(err, &errno)
	if errno > math.MaxUint8 { // macOS has none, and one cut to its low byte would name another
		errno = 0
	}
	return []byte{step, byte(errno)}
}

// shimRefusal is the error of a start whose shim's report is b: nil for shimReady alone, and for no
// other. An empty one is a shim that ended before it was ready, or a start that skipped the shim. Only
// a nice not lowered, and a disclaim macOS does not give, match ErrNotHeld: every other step is a
// program that could not be started, with the errno inside where there is one.
func shimRefusal(b []byte) error {
	if len(b) == 0 {
		return errShimEnded
	}
	if b[0] == shimReady {
		if len(b) == 1 {
			return nil
		}
		b = b[1:]
	}
	if len(b) != reportMax-1 {
		return errShimReport
	}
	errno := syscall.Errno(b[1])
	switch step := b[0]; {
	case step == stepNice && errno == 0:
		return errLowHelper
	case step == stepNice:
		return fmt.Errorf("%w: %s", errLowHelper, errno.Error())
	case step == stepDisclaim && errno == 0:
		return errDisclaimGone
	case step == stepDisclaim:
		return fmt.Errorf("%w: the spawn's disclaim could not be set: %w", errShimStart, errno)
	case step == stepStart && errno != 0:
		return byErrno(fmt.Errorf("%w: %w", errShimStart, errno), errno)
	case step == stepArgv && errno == 0:
		return fmt.Errorf("%w: its argv is not one Run wrote", errShimStart)
	case step == stepEnv && errno == 0:
		return fmt.Errorf("%w: its environment is not one Run wrote", errShimStart)
	case step == stepEnv:
		return fmt.Errorf("%w: its environment could not be read: %w", errShimStart, errno)
	case step == stepLimit && errno == 0:
		return fmt.Errorf("%w: the open-file limit this process started with could not be put back", errShimStart)
	}
	return errShimReport
}

// programErrnos are the errnos of a start here that are the program's own (ErrNotStarted).
func programErrnos() []syscall.Errno {
	return append(unixErrnos(), syscall.EBADARCH, syscall.EBADEXEC, syscall.EBADMACHO)
}

// programStep is whether an errno of programErrnos that cmd's failed start gave is the program's. A
// shim's start enters the program's Dir and then execs this process's own binary, with one error for
// both, so it is where a look at Dir finds it cannot be entered.
func programStep(cmd *process) bool {
	return len(cmd.Args) == 0 || cmd.Args[0] != disclaimMark || dirFault(cmd.Dir)
}

// startAt starts cmd by start, and gives the check of that start, which Run makes with its other
// starts. Only a shim's start has one: cmd with disclaimMark as its argv[0], which starts the
// program of a Disclaim run or a PriorityLow one. startAt hands the shim, after the program's
// descriptors and never to the program, a pipe it reads env, the program's environment, from, as
// envStream writes it, so no environment is in an argv another local user can read by ps, and the
// write end of a pipe it reports on. ExtraFiles is clipped first, so neither end is written into the
// caller's own slice. The environment is the one os/exec gives a program it starts (shimEnv), and one
// it refuses is refused before anything starts. The priority is in the shim's mode word (shimMode).
func startAt(cmd *process, _ Priority, env []string, start func() error) (startCheck, error) {
	if len(cmd.Args) == 0 || cmd.Args[0] != disclaimMark {
		return noReport, start()
	}
	env, err := shimEnv(env)
	if err != nil {
		return nil, err
	}
	er, ew, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("proc: making the pipe the shim reads its environment from: %w", err)
	}
	rr, rw, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("proc: making the pipe the shim reports on: %w", err), er.Close(), ew.Close())
	}
	n := len(cmd.ExtraFiles)
	cmd.ExtraFiles = append(slices.Clip(cmd.ExtraFiles), er, rw)
	err = start()
	cmd.ExtraFiles = cmd.ExtraFiles[:n:n]
	closed := errors.Join(er.Close(), rw.Close())
	if err != nil {
		return nil, errors.Join(err, closed, ew.Close(), rr.Close())
	}
	written := make(chan struct{})
	go func() {
		defer close(written)
		_, _ = ew.Write(envStream(env)) //nolint:errcheck // a stream cut short is the shim's to refuse (envFrom)
		_ = ew.Close()                  //nolint:errcheck // see above
	}()
	return func(done <-chan struct{}) error {
		return shimStarted(endsUnnamed(), cmd, shimEnds{report: rr, env: ew, written: written, closed: closed}, done)
	}, nil
}

// shimEnds is this process's side of a shim it started: report, the read end of the pipe the shim reports
// on, env, the write end of the one its environment goes down, written, closed once that one's writer has
// ended, and closed, how the close of the ends handed to the shim went.
type shimEnds struct {
	report, env *os.File
	written     <-chan struct{}
	closed      error
}

// reportOf is what a shim wrote to r, read to its end, or as far as shows that it is longer than a
// report. Once done is closed, a read still waiting is ended, with os.ErrDeadlineExceeded. The goroutine
// that sees to it has ended when reportOf returns.
func reportOf(r *os.File, done <-chan struct{}) ([]byte, error) {
	read, watched := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watched)
		select {
		case <-done:
			_ = r.SetReadDeadline(time.Unix(1, 0)) //nolint:errcheck // a pipe os.Pipe made takes one; without it the read goes on to its end
		case <-read:
		}
	}()
	b, err := io.ReadAll(io.LimitReader(r, reportMax+1))
	close(read)
	<-watched
	return b, err //nolint:wrapcheck // shimStarted wraps it
}

// shimStarted is the check of a shim's start: what its report says, and whether the ends handed to it
// were closed here (shimEnds). The shim writes shimReady last
// before its exec, at which the pipe closes, or which step it could not take, then exits. Any report but
// shimReady alone is the check's error (shimRefusal), an empty one and one that could not be read too;
// one longer than a report is read no further than shows it is.
// The shim is then killed by by's signal, once by's ask says its
// pid is still its own, as one that has exited is reaped at once where this process ignores SIGCHLD. An
// ask that fails is a no, and its error is given. s.env is closed, so the writer of the environment ends,
// and Run reaps the shim after its group is stopped (g.wait).
// For a start that passed, the check waits for that writer, which ends when the shim has read the whole
// environment or has exited.
// A report not read whole before done was closed is errShimCut, and the shim is sent nothing here: the
// caller ends it, as it ends a tree. One not yet ready by then starts nothing, as its environment and
// its report both end here.
func shimStarted(by unnamedEnd, cmd *process, s shimEnds, done <-chan struct{}) error {
	var err error
	if s.closed != nil {
		err = fmt.Errorf("%w: the ends handed to it could not be closed here: %w", errShimReport, s.closed)
	}
	report, readErr := reportOf(s.report, done)
	_ = s.report.Close() //nolint:errcheck // the read end, read to its end or as far as it could be
	if errors.Is(readErr, os.ErrDeadlineExceeded) {
		_ = s.env.Close() //nolint:errcheck // the writer's end, closed under it so it ends
		<-s.written
		return errShimCut
	}
	if readErr != nil {
		err = errors.Join(err, fmt.Errorf("%w: %w", errShimReport, readErr))
	} else {
		err = errors.Join(err, shimRefusal(report))
	}
	if err == nil {
		<-s.written
		return nil
	}
	is, askErr := by.ask(cmd.Process.Pid)
	if is && askErr == nil {
		_ = signalPid(by.signal, cmd.Process.Pid, syscall.SIGKILL) //nolint:errcheck // a shim that exited already is not killed, and is reaped alike
	}
	_ = s.env.Close() //nolint:errcheck // the writer's end, closed under it so it ends
	return errors.Join(err, askErr)
}

// signalWords is one past the last signal of a word in the shim's argv; typed, never converted.
const signalWords syscall.Signal = 32

// ignoredWord is the signals this process ignores, as signal.Ignored reads them, for the shim's
// argv (disclaimed): bit n of a decimal for each signal n from 1 to 31, but SIGKILL and SIGSTOP,
// which no process ignores. A program started here without the shim keeps each such ignore through
// its exec; the shim, a Go program, keeps only SIGHUP's and SIGINT's, so it ignores them again
// (ignoredOf).
func ignoredWord() string {
	var bits uint64
	for n := range signalWords {
		if n != 0 && n != syscall.SIGKILL && n != syscall.SIGSTOP && signal.Ignored(n) {
			bits |= 1 << n
		}
	}
	return strconv.FormatUint(bits, 10)
}

// shimEnv is env as os/exec gives it to a program it starts, which the shim, started with none,
// cannot: the last entry of each name, in the order of those entries, an entry with no "=" kept as
// it is and an empty one dropped. An entry holding a NUL is errNUL, as os/exec refuses one.
func shimEnv(env []string) ([]string, error) {
	saw := make(map[string]bool, len(env))
	out := make([]string, 0, len(env))
	for _, kv := range slices.Backward(env) {
		if strings.IndexByte(kv, 0) >= 0 {
			return nil, errNUL
		}
		i := strings.Index(kv, "=")
		if i == 0 { // a name that starts with "=", as Windows writes some, is os/exec's too
			i = strings.Index(kv[1:], "=") + 1
		}
		switch {
		case i < 0 && kv != "":
			out = append(out, kv)
		case i >= 0 && !saw[kv[:i]]:
			saw[kv[:i]] = true
			out = append(out, kv)
		}
	}
	slices.Reverse(out)
	return out, nil
}

// envStream is env as the shim reads it from its descriptor (envFrom): the count of its entries,
// then each entry, each ended by a NUL, so that a stream cut short reads as one.
func envStream(env []string) []byte {
	b := strconv.AppendInt(nil, int64(len(env)), 10)
	b = append(b, 0)
	for _, e := range env {
		b = append(append(b, e...), 0)
	}
	return b
}
