//go:build unix

package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall" //nolint:depguard // arch.ports.23: the helper ignores SIGCHLD and reads EINVAL and ESRCH, and signalPid takes kill, none of which package os names
	"time"
)

// releasedModes runs the released-ignored mode, and says whether mode and args are it:
//
//   - released-ignored <binary>: ignores SIGCHLD, starts the helper hold-while <binary> as a tree with
//     EndWithParent, reads the leader's pid, releases its Leader, kills the leader by that pid and waits
//     until no process has it, then calls Leader.Wait. It writes "released ", whether Release gave no
//     error, " refused ", whether Wait gave no state and EINVAL, " reaper ", whether the reaper still
//     runs after both, and a newline. It lets the reaper go before it exits, an error's return too.
func releasedModes(mode string, args []string) (int, bool) {
	if mode != "released-ignored" || len(args) != 1 {
		return 0, false
	}
	signal.Ignore(syscall.SIGCHLD)
	tree, reaper, err := heldTree("hold-while", args[0])
	if err != nil {
		return wrote(0, err), true
	}
	// The reaper kills the leader's group once this helper exits, and with SIGCHLD ignored the kernel
	// reaps the leader however it ends, so a new group may have that id on any return from here. The
	// word lets the reaper go with no kill. Its error is the reaper's wait, which finds no child with
	// SIGCHLD ignored.
	defer func() {
		tree.Leader.mu.Lock()
		defer tree.Leader.mu.Unlock()
		_ = tree.Leader.lettingGo()
	}()
	// Read while the Leader holds it: os.Process.Release sets its own Pid to -1, and a kill of -1
	// reaches every process this one may signal.
	leader := tree.Leader.Pid()
	released := tree.Leader.Release()
	if err := reapedByTheKernel(leader); err != nil {
		return wrote(0, err), true
	}
	state, err := tree.Leader.Wait()
	// The kernel reaps the reaper as it exits, as it does the leader, so a pid that answers is one that runs.
	runs := signalPid(syscall.Kill, reaper, 0) == nil
	return wrote(fmt.Fprintf(os.Stdout, "released %t refused %t reaper %t\n", released == nil, state == nil && errors.Is(err, syscall.EINVAL), runs)), true
}

// heldTree starts the helper mode with args as a tree with EndWithParent, as Start does, and gives
// its reaper's pid too, which Start tells nobody.
func heldTree(mode string, args ...string) (tree Tree, reaper int, err error) {
	exe, err := os.Executable()
	if err != nil {
		return Tree{}, 0, fmt.Errorf("finding the test binary, to start it as the helper %s: %w", mode, err)
	}
	root, err := procOwn(procFS{dir: procMount})
	if err != nil {
		return Tree{}, 0, err
	}
	defer func() { err = errors.Join(err, root.close()) }()
	here, err := place(root)
	if err != nil {
		return Tree{}, 0, err
	}
	cmd := exec.Command(exe, append([]string{helperMode + mode}, args...)...) //nolint:gosec,noctx // the test binary itself, as a helper; the tree outlives every context
	cmd.Env = Bare("GORACE")
	tree, err = detachWith(cmd, Detached{EndWithParent: true}, root, here, detachSeams{reaper: reaperArgv(), beforeGive: func(pid int) { reaper = pid }, end: endsUnnamed()})
	return tree, reaper, err
}

// reapedByTheKernel kills pid, a child of this process, which ignores SIGCHLD, and returns once no
// process has that pid. A pid below 2 is no child's: it is refused, and nothing is sent.
func reapedByTheKernel(pid int) error {
	if pid < 2 {
		return fmt.Errorf("killing the leader: %d is no child's pid, and nothing was sent", pid)
	}
	if err := signalPid(syscall.Kill, pid, syscall.SIGKILL); err != nil {
		return fmt.Errorf("killing the leader %d: %w", pid, err)
	}
	for until := time.Now().Add(goneWithin); time.Now().Before(until); time.Sleep(time.Millisecond) { //nolint:forbidigo // tests.isolation.6: the kernel reaps the leader and tells this process nothing, so its pid is asked for until none has it, for goneWithin at most
		if errors.Is(signalPid(syscall.Kill, pid, 0), syscall.ESRCH) {
			return nil
		}
	}
	return fmt.Errorf("the leader %d was still there %v after its kill, with SIGCHLD ignored", pid, goneWithin)
}
