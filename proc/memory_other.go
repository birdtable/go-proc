//go:build !darwin && !linux && !windows

package proc

// memoryReads is whether this system gives Sampling a figure, and disclaimHere whether it runs a
// Disclaim: neither here.
const (
	memoryReads  = false
	disclaimHere = false
)

// symbol is no private function: this system has none to look up.
func symbol(string) uintptr { return 0 }

// responsibleOther is 0: this system has no responsible process.
func responsibleOther(int) int { return 0 }

// responsibleFor gives none: this system has no responsible process.
func responsibleFor(int) (int, bool) { return 0, false }

// memoryOf is unread: samplingRefused refuses a Sampling here.
func memoryOf(int) (int64, figureState) { return 0, figureUnread }
