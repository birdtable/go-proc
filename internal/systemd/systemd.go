// Package systemd is the module's one check of whether systemd is this system's init, which awake
// asks before a hold, service before it says that a manager runs and proc before it starts a tree in a
// scope. It imports the standard library only.
package systemd

import (
	"errors"
	"io/fs"
	"os"
)

// Folder is the folder that is there while systemd is the system's init, as sd_booted(3) reads it.
const Folder = "/run/systemd/system"

// IsInit says whether systemd is this system's init: Folder is a folder. Where nothing is there, or
// something that is no folder, it is false with no error. A folder that could not be looked at is the
// system's error, and never a plain false.
func IsInit() (bool, error) {
	return isFolder(Folder)
}

func isFolder(path string) (bool, error) {
	fi, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err //nolint:wrapcheck // it names the call and the folder, and each caller wraps it or drops it
	}
	return fi.IsDir(), nil
}
