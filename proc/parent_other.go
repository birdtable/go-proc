//go:build !linux

package proc

// heldThread does nothing here: only Linux has a parent death signal held by a thread. macOS and the
// other Unix systems have the reaper alone, and Windows the run's job.
func heldThread(*process, Cmd) func() { return func() {} }
