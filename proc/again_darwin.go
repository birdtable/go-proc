package proc

import (
	"slices"
	"syscall" //nolint:depguard // arch.ports.23: a missed process is asked by a signal 0, which package os does not name
)

// killAgain is whether a group is killed again until no live process of it answers. macOS needs
// it: a process forked while the group's SIGKILL lands is not reached by it, and it answers a group
// of exited processes not yet reaped with EPERM. An EPERM is not yet the end (missed).
const killAgain = true

// missed is whether group pgid, whose kill was answered EPERM, still holds a live process this one may
// signal. The kernel lists the group's pids under its lock and looks each up after letting go, and
// finds neither a process still being forked nor one exiting (xnu-12377.1.9 bsd/kern/kern_proc.c:4266,
// 805): where a parent ends its fork and exits between the two, the kill finds nobody, answers EPERM
// (kern_sig.c:1675), and the child is live. So the group is listed: a member neither exited nor
// exiting that takes a signal 0 was missed. One that answers it EPERM changed its user, and no
// further kill reaches it. The group is then listed once more, and a pid the first listing did not
// hold is a yes, as a member may have forked it and exited in between. A listing that fails is a yes
// too. The hole left is liveIn's: a process mid-exec is for a moment in no listing.
func missed(signal func(pid int, sig syscall.Signal) error, list func(pgid int) ([]member, error), pgid int) bool {
	first, err := list(pgid)
	if err != nil || slices.ContainsFunc(first, func(m member) bool { return running(pgid, m.pid) && signalPid(signal, m.pid, 0) == nil }) {
		return true
	}
	then, err := list(pgid)
	return err != nil || slices.ContainsFunc(then, func(m member) bool {
		return !slices.ContainsFunc(first, func(f member) bool { return f.pid == m.pid })
	})
}
