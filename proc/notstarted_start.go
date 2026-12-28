//go:build unix || windows

package proc

import (
	"errors"
	"io/fs"
	"slices"
	"syscall" //nolint:depguard // arch.ports.23: whose doing a failed start is is told by its errno, which package os does not name
)

// startFault is err, the error of cmd's own start, or nil: as a refusal that is the program's
// (ofProgram) where the step that failed is the fork and exec, its errno one of the program's and the
// step the program's (programStep), and else as it is. exec opens the null device before that step,
// which fails with another Op.
func startFault(cmd *process, err error) error {
	at, ok := errors.AsType[*fs.PathError](err)
	if !ok || at.Op != "fork/exec" || !programErrno(at.Err) || !programStep(cmd) {
		return err
	}
	return ofProgram{notStarted(err)}
}

// programErrno is whether err holds an errno of programErrnos.
func programErrno(err error) bool {
	errno, ok := errors.AsType[syscall.Errno](err)
	return ok && slices.Contains(programErrnos(), errno)
}
