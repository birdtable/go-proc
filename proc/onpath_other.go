//go:build !windows

package proc

import (
	"os"
	"os/exec" //nolint:depguard // cli.process.1: LookPath alone is used, and nothing is started
)

// separators are what no file's name holds here.
const separators = "/"

// startable is whether the file at the absolute path file is a regular one this process's user may
// execute. exec.LookPath of a path with a / in it reads no PATH, and asks the system for that access.
func startable(file string) bool {
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	_, err = exec.LookPath(file)
	return err == nil
}

// shellScript is false: the system itself starts a script that starts with #! here.
func shellScript(string) bool { return false }
