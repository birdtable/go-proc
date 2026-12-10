//go:build !darwin && !linux && !windows

package proc

// lowHere is whether this system starts a PriorityLow run, and lowBySelf whether it does so through
// this binary: neither here, where a nice is the whole process's and no shim lowers one
// (priorityRefused).
const (
	lowHere   = false
	lowBySelf = false
)

// startAt runs start: a PriorityLow run is refused here before it.
func startAt(_ *process, _ Priority, start func() error) error { return start() }
