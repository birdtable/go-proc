//go:build unix

package proc

import (
	"io/fs"
	"slices"
	"syscall" //nolint:depguard // arch.ports.23: the exec that makes this process another program, and the lock a fork holds, which package os does not give
)

// replace is Replace, once its path, args and environ are found fit. ForkLock is held over the exec, as
// Go holds it for each fork: a descriptor made and marked to close at exec in two steps with the lock
// read-held is marked by then. What macOS marks under no lock is not covered, as Replace's doc says.
func replace(path string, args, environ []string) error {
	environ, err := execEnv(environ)
	if err != nil {
		return err
	}
	syscall.ForkLock.Lock()
	defer syscall.ForkLock.Unlock()
	err = syscall.Exec(path, slices.Concat([]string{path}, args), environ) //nolint:forbidigo,gosec // cli.process.1: proc is the runner, and this is its one exec of the caller's own process; G204: the program is the caller's, by an absolute path, with arguments no shell reads
	return byErrno(notStarted(&fs.PathError{Op: "exec", Path: path, Err: err}), err)
}
