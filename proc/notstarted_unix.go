//go:build unix

package proc

import (
	"os"
	"syscall" //nolint:depguard // arch.ports.23: the errnos of a start that are the program's own, most of which package os does not name
)

// unixErrnos are the errnos every Unix gives a start for the program's Path, its file or its Dir. EPERM
// is not one, as a filter gives it for the fork, nor E2BIG, which is the arguments'.
func unixErrnos() []syscall.Errno {
	return []syscall.Errno{
		syscall.ENOENT, syscall.EACCES, syscall.ENOTDIR, syscall.ENOEXEC, syscall.ELOOP, syscall.ENAMETOOLONG, syscall.ETXTBSY,
	}
}

// dirFault is whether dir, a run's Dir, cannot be entered now for a reason of its own: it is gone, is no
// folder, or this process may not search it, which the stat of its own dot answers as chdir does. It
// is asked only once a start through a shim has failed, and only chooses between two refusals.
func dirFault(dir string) bool {
	if dir == "" {
		return false
	}
	_, err := os.Stat(dir + "/.") //nolint:gosec,nolintlint // G703: the caller's own Dir, which its run just failed to enter; a look alone. gosec finds it on macOS and not on Linux
	return programErrno(err)
}
