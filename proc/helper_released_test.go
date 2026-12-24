//go:build unix

package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall" //nolint:depguard // arch.ports.23: the helper ignores SIGCHLD and reads EINVAL and ESRCH, and signalPid takes kill, none of which package os names
	"time"
)

// releasedModes runs the released-ignored, unnamed-ignored and run-ignored modes, and says whether mode
// and args are one of them:
//
//   - run-ignored: runIgnored's.
//   - unnamed-ignored <start|foreground>: unnamedIgnored's.
//   - released-ignored <binary>: ignores SIGCHLD, starts the helper hold-while <binary> as a tree with
//     EndWithParent, reads the leader's pid, releases its Leader, kills the leader by that pid and waits
//     until no process has it, then calls Leader.Wait. It writes "released ", whether Release gave no
//     error, " refused ", whether Wait gave no state and EINVAL, " reaper ", whether the reaper still
//     runs after both, and a newline. It lets the reaper go before it exits, an error's return too.
func releasedModes(mode string, args []string) (int, bool) {
	if mode == "unnamed-ignored" && len(args) == 1 {
		return unnamedIgnored(args[0]), true
	}
	if mode == "run-ignored" && len(args) == 0 {
		return runIgnored(), true
	}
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
	tree, err = treeBy(endsUnnamed(), func(_, pid int) { reaper = pid }, mode, args...)
	return tree, reaper, err
}

// treeBy starts the helper mode with args as a tree with EndWithParent, as Start does, but for end, how
// a leader that cannot be named is ended, and began, which is handed the leader's pid and the reaper's
// once both have started and before the tree is named.
func treeBy(end unnamedEnd, began func(leader, reaper int), mode string, args ...string) (tree Tree, err error) {
	exe, err := os.Executable()
	if err != nil {
		return Tree{}, fmt.Errorf("finding the test binary, to start it as the helper %s: %w", mode, err)
	}
	root, err := procOwn(procFS{dir: procMount})
	if err != nil {
		return Tree{}, err
	}
	defer func() { err = errors.Join(err, root.close()) }()
	here, err := place(root)
	if err != nil {
		return Tree{}, err
	}
	cmd := exec.Command(exe, append([]string{helperMode + mode}, args...)...) //nolint:gosec,noctx // the test binary itself, as a helper; the tree outlives every context
	cmd.Env = Bare("GORACE")
	return detachWith(cmd, Detached{EndWithParent: true}, root, here, detachSeams{reaper: reaperArgv(), beforeGive: func(reaper int) { began(cmd.Process.Pid, reaper) }, end: end})
}

// unnamedIgnored ignores SIGCHLD and starts the helper exit-code 0, as Start does where by is start and
// as Foreground does where it is foreground, and waits, before the tree is named, until the kernel has
// reaped it. It writes "sends ", how many signals were sent by number, which are counted and not sent,
// " failed ", whether the start was an error, and a newline.
func unnamedIgnored(by string) int {
	signal.Ignore(syscall.SIGCHLD)
	sends := 0
	end := unnamedEnd{signal: func(int, syscall.Signal) error { sends++; return nil }, ask: stillChild, pause: func() {}}
	var late error
	gone := func(leader int) { late = reapedElsewhere(leader) }
	var err error
	if by == "start" {
		_, err = treeBy(end, func(leader, _ int) { gone(leader) }, "exit-code", "0")
	} else {
		var exe string
		if exe, err = os.Executable(); err != nil {
			return wrote(0, err)
		}
		_, err = foreground(context.Background(), Fore{Path: exe, Args: []string{helperMode + "exit-code", "0"}, Env: Bare("GORACE"), Forward: []os.Signal{}},
			procFS{dir: procMount}, foreSeams{end: end, began: gone})
	}
	if late != nil {
		return wrote(0, late)
	}
	return wrote(fmt.Fprintf(os.Stdout, "sends %d failed %t\n", sends, err != nil))
}

// runIgnored ignores SIGCHLD, starts the helper exit-code 0 as Run starts a program, waits until the
// kernel has reaped it, and ends the group as Run does. It writes "sends ", how many signals were sent,
// which are counted and not sent, " left ", Left, " failed ", whether the end was an error, and a newline.
func runIgnored() int {
	signal.Ignore(syscall.SIGCHLD)
	exe, err := os.Executable()
	if err != nil {
		return wrote(0, err)
	}
	cmd := exec.CommandContext(context.Background(), exe, helperMode+"exit-code", "0") //nolint:gosec // the test binary itself, as a helper
	cmd.Env = Bare("GORACE")
	g, err := grouped(cmd, 0, 0, Limits{}, nil, false)
	if err != nil {
		return wrote(0, err)
	}
	sends := 0
	g.signal = func(int, syscall.Signal) error { sends++; return nil }
	if err := g.start(context.Background()); err != nil {
		return wrote(0, err)
	}
	if err := reapedElsewhere(cmd.Process.Pid); err != nil {
		return wrote(0, err)
	}
	killed, waited := g.wait()
	return wrote(fmt.Fprintf(os.Stdout, "sends %d left %t failed %t\n", sends, g.leftOver(), errors.Join(gone(killed), waited) != nil))
}

// reapedElsewhere returns once pid, a child of this process that exits, is no child of it any more: the
// kernel has reaped it, where this process ignores SIGCHLD, or a Wait in another goroutine has. It sends
// nothing.
func reapedElsewhere(pid int) error {
	for until := time.Now().Add(goneWithin); time.Now().Before(until); time.Sleep(time.Millisecond) { //nolint:forbidigo // tests.isolation.6: what reaps the leader tells this caller nothing, so it is asked after until it is no child, for goneWithin at most
		if is, err := stillChild(pid); err != nil || !is {
			return err
		}
	}
	return fmt.Errorf("the leader %d was still an unreaped child after %v", pid, goneWithin)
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
