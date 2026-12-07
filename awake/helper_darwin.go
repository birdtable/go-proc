package awake

import (
	"fmt"
	"strconv"
)

// caffeinate is macOS's own tool, at the path macOS installs it.
const caffeinate = "/usr/bin/caffeinate"

// helperSays: caffeinate writes nothing, so Hold returns at once, and a caffeinate that fails is
// release's error.
const helperSays = false

// helper is caffeinate's argv for pid.
func helper(pid int) ([]string, error) {
	return caffeinateArgv(pid, caffeinate)
}

// caffeinateArgv is the argv of the caffeinate at path: -i, an assertion against idle system sleep,
// and -w, held until pid ends. A path that is no file is errNoWay.
func caffeinateArgv(pid int, path string) ([]string, error) {
	if !isFile(path) {
		return nil, fmt.Errorf("%w: %s is no file", errNoWay, path)
	}
	return []string{path, "-i", "-w", strconv.Itoa(pid)}, nil
}
