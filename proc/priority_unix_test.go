//go:build unix

package proc

// lowPriority is the priority, as ownPriority reads it, a PriorityLow program of a caller at
// caller is given: its nice, lowered.
func lowPriority(caller int) int { return lowNice(caller) }
