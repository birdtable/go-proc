//go:build !darwin && !linux && !windows

package proc

import "errors"

// lowHere is whether this system starts a PriorityLow run, and lowBySelf whether it does so through
// this binary: neither here, where a nice is the whole process's and no shim lowers one
// (priorityRefused).
const (
	lowHere   = false
	lowBySelf = false
)

// startAt runs start: a PriorityLow run is refused here before it.
func startAt(_ *process, _ Priority, _ []string, start func() error) (func() error, error) {
	return noReport, start()
}

// ownNice is refused: no system here starts a detached tree.
func ownNice() (int, error) { return 0, errors.ErrUnsupported }

// idsSet is false: only macOS starts a PriorityLow run through its own binary (lowBySelf), whose
// shim reads its ids.
func idsSet() bool { return false }

// ignoredWord is empty: no shim starts a program here (disclaimed).
func ignoredWord() string { return "" }
