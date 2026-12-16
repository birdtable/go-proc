//go:build !linux && !darwin && !windows

package proc

// parentHeld is whether this system holds EndWithParent: not here, where no CI job proves the reaper.
const parentHeld = false
