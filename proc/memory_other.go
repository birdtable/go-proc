//go:build !darwin && !linux && !windows

package proc

// memoryReads is whether this system gives Sampling a figure, and disclaimHere whether it runs a
// Disclaim: neither here.
const (
	memoryReads  = false
	disclaimHere = false
)

// memoryOf is unread: samplingRefused refuses a Sampling here.
func memoryOf(int) (int64, figureState) { return 0, figureUnread }
