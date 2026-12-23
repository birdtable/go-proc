package awake

import (
	"fmt"
	"strconv"

	"github.com/birdtable/go-proc/internal/systemd"
)

// The programs of the Linux hold, at the paths systemd, coreutils and the system install them.
const (
	inhibit = "/usr/bin/systemd-inhibit"
	tail    = "/usr/bin/tail"
	shell   = "/bin/sh"
)

// tailScript is what /bin/sh runs, which systemd-inhibit starts once logind has granted the lock: it
// writes one line, then becomes the tail of $1, waiting on pid $2. The paths and pid are its
// arguments, never its text.
const tailScript = `echo held && exec "$1" --pid="$2" -f /dev/null`

// helperSays: systemd-inhibit runs its command only once logind holds the lock, and the command's
// line says so. A systemd-inhibit that exits first was refused.
const helperSays = true

// helper is systemd-inhibit's argv for pid.
func helper(pid int) ([]string, error) {
	return inhibitArgv(pid, program(), inhibit, tail, systemd.IsInit)
}

// inhibitArgv is the argv of the systemd-inhibit at path that holds logind's block on sleep and idle,
// named who, while the tail at tailPath waits for pid's end, run by /bin/sh once the lock is held so
// that it first writes a line. A path that is no file, or a booted that does not say that systemd is
// this system's init, is errNoWay.
func inhibitArgv(pid int, who, path, tailPath string, booted func() (bool, error)) ([]string, error) {
	for _, p := range []string{path, tailPath} {
		if !isFile(p) {
			return nil, fmt.Errorf("%w: %s is no file", errNoWay, p)
		}
	}
	if on, err := booted(); err != nil || !on {
		return nil, fmt.Errorf("%w: systemd is not this system's init (%s is no folder)", errNoWay, systemd.Folder)
	}
	return []string{
		path, "--what=sleep:idle", "--mode=block", "--who=" + who, "--why=pid " + strconv.Itoa(pid) + " runs",
		shell, "-c", tailScript, "sh", tailPath, strconv.Itoa(pid),
	}, nil
}
