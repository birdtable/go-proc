package proc

// memoryReads is whether this system gives Sampling a figure, and disclaimHere whether it runs a
// Disclaim.
const (
	memoryReads  = true
	disclaimHere = true
)

// memoryOf is pid's figure, its phys_footprint.
func memoryOf(pid int) (int64, figureState) { return footprint(pid) }

// responsibleOther is root's responsible process where that is another (Memory.Responsible): 0
// where root is its own, -1 where macOS would not say.
func responsibleOther(root int) int {
	switch r, ok := responsibleFor(root); {
	case !ok:
		return -1
	case r == root:
		return 0
	default:
		return r
	}
}
