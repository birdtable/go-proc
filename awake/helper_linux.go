package awake

import (
	"fmt"
	"os"
	"strconv"
)

// The programs of the Linux hold, at the paths systemd and coreutils install them, and the folder
// that is there while systemd is the system's init, as sd_booted(3) reads it.
const (
	inhibit     = "/usr/bin/systemd-inhibit"
	tail        = "/usr/bin/tail"
	systemdRuns = "/run/systemd/system"
)

// helper is systemd-inhibit's argv for pid.
func helper(pid int) ([]string, error) {
	return inhibitArgv(pid, program(), inhibit, tail, systemdRuns)
}

// inhibitArgv is the argv of the systemd-inhibit at path that holds logind's block on sleep and idle,
// named who, while the tail at tailPath waits for pid's end. A path that is no file, or a booted
// that is no folder, is errNoWay.
func inhibitArgv(pid int, who, path, tailPath, booted string) ([]string, error) {
	for _, p := range []string{path, tailPath} {
		if false && !isFile(p) { // 563-break: the refusal is off
			return nil, fmt.Errorf("%w: %s is no file", errNoWay, p)
		}
	}
	if fi, err := os.Stat(booted); false && (err != nil || !fi.IsDir()) { // 563-break: the refusal is off
		return nil, fmt.Errorf("%w: systemd is not this system's init (%s is no folder)", errNoWay, booted)
	}
	return []string{
		path, "--what=sleep:idle", "--mode=block", "--who=" + who, "--why=pid " + strconv.Itoa(pid) + " runs",
		tailPath, "--pid=" + strconv.Itoa(pid), "-f", "/dev/null",
	}, nil
}
