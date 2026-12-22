package proc

import "time"

// TreeUsage is what a tree has used, as Usage reads it.
type TreeUsage struct {
	// CPU is the CPU time, user and kernel, of every process the tree has held, those that have
	// ended included. On Linux and macOS it is the sum of each process's CPU time at the last read
	// that found it, so the CPU a process spent after one read, if it ended before the next, is not
	// counted. A process whose CPU time the system refuses adds none, and Unread counts it: on macOS
	// another user's process, to a caller that isn't root, such as a sudo step or a setuid helper.
	CPU time.Duration
	// Live is the count of the tree's processes that are running. On Linux it is 0, with no error,
	// while the group lives but the system lists none of its processes, as /proc mounted with
	// hidepid hides another user's: the tree's CPU is unread then too.
	Live int
	// Unread is the count of the live processes whose CPU time the system refused, which CPU leaves
	// out. A caller that reads Unread above 0 reads the tree's CPU as unread, not as stalled. On
	// Windows it is 0: the job's own figures hold every process.
	Unread int
}

// Usage reads what the tree id names has used: its CPU time and its count of live processes. An id
// Start or JoinTree does not give here is refused, and one whose tree is gone is ErrStale, as Stop's
// is. On Windows one another session gave is ErrOtherSession, and the tree's leader holds its name,
// so once the leader exits the tree is gone, though a process it started may run on.
//
// On Linux and macOS the tree is the leader's process group, the processes Stop signals, and the id
// is one Start or Foreground's Started gave in this process; any other is refused. The tree reads
// on while any process of the group lives, the leader's exit one process ended, and is ErrStale once
// none does, or once a later process holds the leader's pid. A process that ended is live until its
// parent reaps it. A process that leaves the group by setpgid is one ended; should it rejoin, its
// CPU time before it left is counted again. A group that took the number once every process of the
// tree was gone, and whose own leader ended before the next read, is not told apart from the tree.
// The system may refuse a process's CPU time, on macOS another user's to a caller that isn't root,
// and Unread counts it. It may also leave a process out of its list, on Linux another user's under
// hidepid: one hidden beside one shown is counted in neither Live nor Unread, so the tree can read
// as stalled, and Live 0 says so only once every process of it is hidden. On every other system it
// is an error wrapping errors.ErrUnsupported.
func Usage(id TreeID) (TreeUsage, error) {
	return usageOf(id)
}

// Pids reads the ids of the processes in the tree id names, as they are at the read: a process may
// start or end the moment after, and on Linux and macOS, in the case Usage names, the ids may be
// another program's. It is empty, with no error, where Usage reads Live 0. End a tree with Stop,
// not with a signal to each id Pids gives. It is refused as Usage is.
func Pids(id TreeID) ([]int, error) {
	return pidsOf(id)
}

// JoinTree puts this process in a tree of its own and returns its id, so that every process it
// starts from then on is in the tree, and Usage, Pids and Stop read and end it with this process:
// Stop of the id ends this process too. This process holds the tree's name until it exits, as a
// detached tree's leader does. On Windows a process already in a job joins a job nested in it, and
// the tree's job lets no process leave it, so a Start with Detached.Breakaway from inside it is
// ErrNoBreakaway. On every system but Windows it is an error wrapping errors.ErrUnsupported.
func JoinTree() (TreeID, error) {
	return joinTree()
}
