//go:build unix

package service

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall" //nolint:depguard // arch.ports.23: the open's O_NOFOLLOW, O_NONBLOCK and O_NOCTTY, and the ELOOP and EISDIR it refuses with, which package os does not name
)

// makeLog makes the file at path owner-only (0600) when it is absent, and refuses one already there
// that is not a regular file or that grants its group or others any permission; an empty path is no
// log, and nothing is made. It is opened, not statted, so what is checked is what is at path then:
// with O_NOFOLLOW, so a symbolic link there is refused and never followed; read-only, so a file
// there is not changed; and with O_NONBLOCK and O_NOCTTY, so a FIFO or a terminal there neither
// holds the open nor becomes the caller's.
func makeLog(path string) error { return openLog(path, os.O_CREATE) }

// logFree is makeLog's refusal of what is at path, and makes no file: one that is absent is no error.
func logFree(path string) error {
	if err := openLog(path, 0); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// openLog is makeLog, with create os.O_CREATE to make the file when it is absent and 0 not to.
func openLog(path string, create int) error {
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|create|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0o600) //nolint:gosec // G304: the path is the plan's Log, which the caller names and Plan.check has held absolute and clean; the open is the check
	switch {
	case errors.Is(err, syscall.ELOOP):
		return refuse("the log %s is a symbolic link, and the package makes the log or takes a regular file there", path)
	case errors.Is(err, syscall.EISDIR):
		return refuse("the log %s is a folder, not a regular file", path)
	}
	if err != nil {
		return fmt.Errorf("the log %s could not be made or opened: %w", path, err)
	}
	defer f.Close() //nolint:errcheck // opened read-only, so its close loses nothing
	info, err := f.Stat()
	switch {
	case err != nil:
		return fmt.Errorf("the log %s could not be read: %w", path, err)
	case !info.Mode().IsRegular():
		return refuse("the log %s is %v, not a regular file", path, info.Mode().Type())
	case info.Mode().Perm()&0o077 != 0:
		return refuse("the log %s has the permissions %v, and a log is the owner's alone (0600): a service's output can hold what only its owner may read", path, info.Mode().Perm())
	}
	return nil
}
