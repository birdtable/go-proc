//go:build linux || darwin || windows

package proc

// parentHeld is whether this system holds EndWithParent: Linux and macOS by the reaper and Windows
// by the run's job, each proven by its own CI job.
const parentHeld = true
