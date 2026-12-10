package proc

import (
	"errors"
	"fmt"
	"io"
	"os"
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

// reportMax is the most of a shim's report startAt reads: a reason is a line.
const reportMax = 4096

// startAt runs start, the start of cmd, at p. For PriorityLow, cmd is the shim (prepare), and startAt
// hands it a pipe's write end after the program's descriptors, which the program does not inherit,
// then reads the pipe: the shim writes why it could not lower its nice or start the program, then
// exits, and at its exec the pipe closes with nothing written. A reason read is the start's error,
// which wraps ErrRefused and ErrNotHeld, and the shim, which started nothing, is waited for here.
func startAt(cmd *process, p Priority, start func() error) error {
	if p != PriorityLow {
		return start()
	}
	r, w, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("proc: making the pipe the shim reports on: %w", err)
	}
	defer r.Close() //nolint:errcheck // the read end, read to its end below or not at all
	n := len(cmd.ExtraFiles)
	cmd.ExtraFiles = append(cmd.ExtraFiles, w)
	err = start()
	cmd.ExtraFiles = cmd.ExtraFiles[:n:n]
	if err := errors.Join(err, w.Close()); err != nil {
		return reaped(cmd, err)
	}
	report, err := io.ReadAll(io.LimitReader(r, reportMax))
	switch {
	case err != nil:
		return reaped(cmd, fmt.Errorf("%w: its report could not be read: %w", errLowHelper, err))
	case len(report) > 0:
		return reaped(cmd, fmt.Errorf("%w: %s", errLowHelper, report))
	}
	return nil
}

// reaped is err, after cmd, if it started, is killed by signalPid, as every signal the package
// sends, and waited for: a shim that reported its failure, or that is not known to have started the
// program, runs nothing more.
func reaped(cmd *process, err error) error {
	if cmd.Process == nil {
		return err
	}
	_ = signalPid(syscall.Kill, cmd.Process.Pid, syscall.SIGKILL) //nolint:errcheck // a shim that exited already is not killed, and is waited for alike
	_ = cmd.Wait()                                                //nolint:errcheck // the shim's own end, which is err
	return err
}
