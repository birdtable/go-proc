package proc

import (
	"io"
	"os"
)

// separators are what no file's name holds here: : ends a drive, or starts a stream of a file.
const separators = `/\:`

// startable is whether file, a path that ends in .exe, is there and no folder, device or pipe: before
// Windows 11 nul.exe is a device in any folder. A Store app's alias is a reparse point os.Stat gives
// as irregular, and Windows starts it, so a regular file is not asked for. exec.LookPath is not used:
// with no a.exe there it goes on to a.exe.bat, by PATHEXT.
func startable(file string) bool {
	info, err := os.Stat(file)
	return err == nil && info.Mode()&(os.ModeDir|os.ModeDevice|os.ModeNamedPipe) == 0
}

// shellScript is whether file is a regular file that starts with #!. Its kind is asked first, so
// nothing is read from a device or a pipe.
func shellScript(file string) bool {
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(file) //nolint:gosec // G304: the caller's PATH names the folder, and two bytes are read and not given back
	if err != nil {
		return false
	}
	defer f.Close() //nolint:errcheck // opened read-only, so its close loses nothing
	var head [2]byte
	_, err = io.ReadFull(f, head[:])
	return err == nil && string(head[:]) == "#!"
}
