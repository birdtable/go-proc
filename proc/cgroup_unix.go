//go:build unix && !linux

package proc

// place has nothing to place cmd in here.
func (*runCgroup) place(*process) error { return nil }

// passedLimit is false here: no cgroup's limit was passed.
func (*runCgroup) passedLimit() bool { return false }

// startFailed is err, a failed start, inside ErrRefused (notStarted): the start here is one fork and
// exec, which gives its error before the program's first instruction.
func (*runCgroup) startFailed(err error) error { return notStarted(err) }
