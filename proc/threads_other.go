//go:build !linux

package proc

// threadsHere is whether ThreadsOf reads this system: it does not.
const threadsHere = false

// threadsOf refuses: no thread's own switches are read here.
func threadsOf(int) ([]Thread, error) { return nil, errNoThreads }
