package proc

import (
	"runtime"
	"syscall" //nolint:depguard // arch.ports.23: the leader's parent death signal is SysProcAttr's Pdeathsig, and a pid namespace its CLONE_NEWPID, which package os does not name
)

// heldThread gives the leader of a run with EndWithParent Linux's parent death signal, SIGKILL, and
// holds the calling goroutine to its thread until the returned func is called: Run calls it before
// the start and the func once the leader is reaped. Linux sends the signal when the thread that
// started the leader ends, not the process, as syscall.SysProcAttr's Pdeathsig says, and the
// runtime ends a thread only when a goroutine locked to it exits locked, which Run's never does:
// so the thread of the leader's start outlives the leader. It is a second guard beside the reaper, for the leader alone, from its
// fork on, before the reaper is given the group. Two runs are given none, the reaper alone:
//   - PriorityLow, which Linux starts on a goroutine of its own that exits locked (startAt), so its
//     thread ends at once, and the signal with it;
//   - one whose leader starts in a pid namespace of its own (Limits.Contained): there it reads its
//     parent as pid 0, which os/exec's start takes for a parent already gone, and kills it at once.
//
// The kernel clears the signal when the leader changes its user itself, or execs a setuid or
// file-capability program; a Credential does not, as Go's start sets the signal after it. The
// reaper still reaches the group. Every other run is left as it is.
func heldThread(cmd *process, c Cmd) func() {
	a := cmd.SysProcAttr
	if !c.EndWithParent || c.Priority == PriorityLow || a == nil || a.Cloneflags&syscall.CLONE_NEWPID != 0 {
		return func() {}
	}
	a.Pdeathsig = syscall.SIGKILL
	runtime.LockOSThread()
	return runtime.UnlockOSThread
}
