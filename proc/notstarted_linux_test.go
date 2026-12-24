package proc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall" //nolint:depguard // arch.ports.23: the row gives a start's EACCES, as os/exec gives it
	"testing"
)

// TestACloneThatFailsLeavesNoClone: a start into a cgroup whose clone fails, its folder being an
// ordinary one and no cgroup's, leaves noClone in its PidFD, so its error is no ErrNotStarted, though
// it be EACCES. One whose clone made the child, which then finds no program, leaves -1, and is
// ErrNotStarted; and one that starts leaves the leader's pidfd, which started closes. The last two ask
// for no cgroup, so the row needs none.
//
// What it costs when this fails: Go writes PidFD at another step than before, and a cgroup this process
// may not start into reads as a program it may not run, or a missing program as the host's doing; or
// each run held to a limit leaves a descriptor open.
func TestACloneThatFailsLeavesNoClone(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	placed := func(path string, args ...string) (*runCgroup, *process) {
		t.Helper()
		dir, err := os.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		tree := &runCgroup{dir: dir}
		cmd := &process{Path: path, Args: append([]string{path}, args...), Env: Bare("GORACE")}
		if err := tree.place(cmd); err != nil {
			t.Fatal(err)
		}
		return tree, cmd
	}
	denied := &fs.PathError{Op: "fork/exec", Path: exe, Err: syscall.EACCES}

	tree, cmd := placed(exe, helperMode+"touch", filepath.Join(t.TempDir(), "started"))
	if err := cmd.Start(); err == nil {
		_ = cmd.Wait()
		t.Fatal("a start into a folder that is no cgroup started, want its clone refused")
	}
	if *tree.pidfd != noClone {
		t.Errorf("a start whose clone failed left the pidfd %d, want %d", *tree.pidfd, noClone)
	}
	if err := startFault(cmd, denied); errors.Is(err, ErrNotStarted) {
		t.Errorf("EACCES of a start whose clone failed: %v, want no ErrNotStarted", err)
	}
	if err := tree.started(); err != nil {
		t.Error(err)
	}

	tree, cmd = placed(filepath.Join(t.TempDir(), "absent"))
	cmd.SysProcAttr.UseCgroupFD = false
	err = startFault(cmd, cmd.Start())
	if !errors.Is(err, ErrNotStarted) || !errors.Is(err, fs.ErrNotExist) || *tree.pidfd != -1 {
		t.Errorf("a start of a program that is not there: %v, pidfd %d, want ErrNotStarted, fs.ErrNotExist and -1", err, *tree.pidfd)
	}
	if err := tree.started(); err != nil {
		t.Error(err)
	}

	tree, cmd = placed(exe, helperMode+"touch", filepath.Join(t.TempDir(), "started"))
	cmd.SysProcAttr.UseCgroupFD = false
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if *tree.pidfd < 0 {
		t.Errorf("a start that went well left the pidfd %d, want the leader's", *tree.pidfd)
	}
	if err := tree.started(); err != nil || tree.pidfd != nil {
		t.Errorf("started after it: %v, its pidfd kept %t, want it closed and let go", err, tree.pidfd != nil)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("the program: %v, want exit 0", err)
	}
}
