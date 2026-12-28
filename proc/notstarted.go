package proc

import "fmt"

// ErrNotStarted is matched by each refusal whose cause is the caller's own program: it could not be
// started by its Path, its file or its Dir. So a caller tells a program that is missing, or is none,
// from a host that could not hold or serve the run, by Run, Start, Foreground and Replace alike. It wraps
// ErrRefused, and the system's error is inside: fs.ErrNotExist, fs.ErrPermission and the errno match.
//
// It goes by the errno the start gave, and by a list of those that are the program's:
//   - on Unix ENOENT, EACCES, ENOTDIR, ENOEXEC, ELOOP, ENAMETOOLONG and ETXTBSY, and on macOS
//     EBADARCH, EBADEXEC and EBADMACHO too;
//   - on Windows ERROR_FILE_NOT_FOUND, ERROR_PATH_NOT_FOUND, ERROR_SHARING_VIOLATION,
//     ERROR_BAD_NETPATH, ERROR_INVALID_NAME, ERROR_BAD_EXE_FORMAT, ERROR_EXE_MACHINE_TYPE_MISMATCH
//     and ERROR_DIRECTORY.
//
// Every other errno gives ErrRefused alone, and so does a start that failed for want of processes,
// memory or descriptors, a cgroup, a job or a pipe that could not be made, and a Limits.Contained the
// host refuses, whatever the errno. No Cmd refused for what it asks matches it, but one with
// Limits.Contained whose Dir is gone, cannot be entered or is no folder, which is the Dir's doing.
//
// What it cannot tell: on Unix a Dir that is gone and a program that is gone give the same
// fs.ErrNotExist, and on Windows a Dir that is gone gives ERROR_DIRECTORY, not fs.ErrNotExist, but for a relative
// Path whose name is no .exe or .com; a caller that has to know which it was looks at the Dir itself. On Windows a file
// this user may not run gives ErrRefused alone, as ERROR_ACCESS_DENIED is also a job's refusal of the
// same call. On Unix an EACCES by which a security module refuses the fork of a run with no cgroup
// reads as the program's.
var ErrNotStarted = fmt.Errorf("%w: its Path, its file or its Dir could not be used", ErrRefused)

// errNotStarted is what ofProgram matches: the value ErrNotStarted was given here.
var errNotStarted = ErrNotStarted

// ofProgram is a refusal whose cause is the caller's own program: it is ErrNotStarted too, and its
// text is the refusal's own. It is put on the error of the one step that is the program's, where that
// step is made, so no error of the host's beside it is read as the program's.
type ofProgram struct{ error }

// Is is whether target is ErrNotStarted, as it was given here.
func (ofProgram) Is(target error) bool { return target == errNotStarted }

// Unwrap is the refusal, which wraps ErrRefused and the system's error.
func (p ofProgram) Unwrap() error { return p.error }

// byErrno is refusal, whose cause the system gave as err, as the program's where err's errno is one of
// the program's (programErrno), and else as it is.
func byErrno(refusal, err error) error {
	if !programErrno(err) {
		return refusal
	}
	return ofProgram{refusal}
}

// containedDir is the refusal of a Contained run whose Dir, dir, is no folder it can start in, by err,
// what a look at it gave, or nil where dir is there and is no folder.
func containedDir(dir string, err error) error {
	if err == nil {
		return ofProgram{fmt.Errorf("%w: %s", errContainedDir, dir)}
	}
	return byErrno(fmt.Errorf("%w: %w", errContainedDir, err), err)
}
