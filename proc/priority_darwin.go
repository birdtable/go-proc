package proc

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: the shim is killed by signalPid, which takes syscall's Kill and signal
)

// lowHere is whether this system starts a PriorityLow run, and lowBySelf whether it does so through
// this binary: macOS keeps a nice per process, so the shim, a process of its own, lowers its own
// before it becomes the program (disclaimShim).
const (
	lowHere   = true
	lowBySelf = true
)

// errLowHelper is a shim that could not lower its nice or start the program, which then never ran:
// the reason the shim gave follows it.
var errLowHelper = notHeld{fmt.Errorf("%w: the shim that starts the program at PriorityLow could not: %w", ErrRefused, errors.ErrUnsupported)}

// ownNice is this process's nice, which a child is born with.
func ownNice() (int, error) {
	return syscall.Getpriority(syscall.PRIO_PROCESS, 0) //nolint:wrapcheck // resetFrom wraps it, and names the read
}

// reportMax is the most of a shim's report the check of its start reads: a reason is a line.
const reportMax = 4096

// startAt starts cmd by start at p, and gives the check of that start, which Run makes with its
// other starts. Only a shim's start has one: cmd with disclaimMark as its argv[0], which starts the
// program of a Disclaim run or a PriorityLow one. startAt hands the shim, after the program's
// descriptors and never to the program, a pipe it reads env, the program's environment, from, as
// envStream writes it, so no environment is in an argv another local user can read by ps; and for
// PriorityLow a pipe's write end it reports on. ExtraFiles is clipped first, so neither end is
// written into the caller's own slice. The environment is the one os/exec gives a program it starts
// (shimEnv), and one it refuses is refused before anything starts.
func startAt(cmd *process, p Priority, env []string, start func() error) (func() error, error) {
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
	var rr, rw *os.File
	if p == PriorityLow {
		if rr, rw, err = os.Pipe(); err != nil {
			return nil, errors.Join(fmt.Errorf("proc: making the pipe the shim reports on: %w", err), er.Close(), ew.Close())
		}
	}
	n := len(cmd.ExtraFiles)
	cmd.ExtraFiles = append(slices.Clip(cmd.ExtraFiles), er)
	if rw != nil {
		cmd.ExtraFiles = append(cmd.ExtraFiles, rw)
	}
	err = start()
	cmd.ExtraFiles = cmd.ExtraFiles[:n:n]
	closed := errors.Join(er.Close(), closeOf(rw))
	if err != nil {
		return nil, errors.Join(err, closed, ew.Close(), closeOf(rr))
	}
	written := make(chan struct{})
	go func() {
		defer close(written)
		_, _ = ew.Write(envStream(env)) //nolint:errcheck // a stream cut short is the shim's to refuse (envFrom)
		_ = ew.Close()                  //nolint:errcheck // see above
	}()
	return func() error { return shimStarted(endsUnnamed(), cmd, rr, ew, written, closed) }, nil
}

// shimStarted is the check of a shim's start: the reason r, the read end of the pipe it reports
// on, carries (nil but for PriorityLow), and closed, the parent's close of the ends it handed on.
// The shim writes why it could not lower its nice or start the program, then exits, and at its
// exec the pipe closes with nothing written. A reason is the check's error, which wraps ErrRefused
// and ErrNotHeld; the shim, which started nothing, is then killed by by's signal, once by's ask says its
// pid is still its own, as one that has exited is reaped at once where this process ignores SIGCHLD. An
// ask that fails is a no, and its error is given. ew is closed, so the writer of the environment ends,
// and Run reaps the shim after its group is stopped (g.wait).
// With no reason, the check waits for that writer, which ends when the shim has read the whole
// environment or has exited.
func shimStarted(by unnamedEnd, cmd *process, r, ew *os.File, written <-chan struct{}, closed error) error {
	var err error
	if closed != nil {
		err = fmt.Errorf("%w: the ends handed to it could not be closed here: %w", errLowHelper, closed)
	}
	if r != nil {
		report, readErr := io.ReadAll(io.LimitReader(r, reportMax))
		_ = r.Close() //nolint:errcheck // the read end, read to its end or as far as it could be
		switch {
		case readErr != nil:
			err = errors.Join(err, fmt.Errorf("%w: its report could not be read: %w", errLowHelper, readErr))
		case len(report) > 0:
			err = errors.Join(err, fmt.Errorf("%w: %s", errLowHelper, report))
		}
	}
	if err == nil {
		<-written
		return nil
	}
	is, askErr := by.ask(cmd.Process.Pid)
	if is && askErr == nil {
		_ = signalPid(by.signal, cmd.Process.Pid, syscall.SIGKILL) //nolint:errcheck // a shim that exited already is not killed, and is reaped alike
	}
	_ = ew.Close() //nolint:errcheck // the writer's end, closed under it so it ends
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

// closeOf is f's close, or nil for no file.
func closeOf(f *os.File) error {
	if f == nil {
		return nil
	}
	return f.Close() //nolint:wrapcheck // the close's own error, joined by its caller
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
