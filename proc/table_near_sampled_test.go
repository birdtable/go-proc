//go:build darwin || linux || windows

package proc

import (
	"os"
	"testing"
	"time"
)

// sameProcess is whether a and b are one process's Proc in what does not change while it runs: its
// pid, parent, group, start and name. Its figures rise and fall between two reads.
func sameProcess(a, b Proc) bool {
	return a.PID == b.PID && a.PPID == b.PPID && a.Group == b.Group && a.Born.Equal(b.Born) && a.Name == b.Name
}

// TestSelfAndChildrenIsThisProcessAndItsDirectChildrenAsTableGivesThem: with a child of this process
// that has a child of its own, SelfAndChildren holds this process and that child, each with the pid,
// parent, group, start and name Table gives it and its figures read, and holds no process whose parent
// is another: not the grandchild, nor any other process Table lists, of which there is one at least.
//
// What it costs when this fails: a caller that ends or counts its own children by it ends or counts a
// process that is not its own, or misses one; or it reads another start or name for a child than Table
// gives, and takes the child for a process that took its pid.
func TestSelfAndChildrenIsThisProcessAndItsDirectChildrenAsTableGivesThem(t *testing.T) {
	t.Parallel()
	parent, grandchild, _ := parentOf(t, "hold-while")
	t.Cleanup(func() { _, _ = EndTree(parent.Process.Pid, 0) })
	self, child := os.Getpid(), parent.Process.Pid
	all, err := Table()
	if err != nil {
		t.Fatal(err)
	}
	near, err := SelfAndChildren()
	if err != nil {
		t.Fatal(err)
	}
	for _, pid := range []int{self, child} {
		p, ok := near[pid]
		if want := all[pid]; !ok || !sameProcess(p, want) {
			t.Errorf("process %d (this one is %d, its child %d) in SelfAndChildren: %+v, %v; want it as Table gives it, %+v", pid, self, child, p, ok, want)
		}
		if !p.ResidentRead || p.Resident <= 0 || !p.CPURead {
			t.Errorf("process %d (this one is %d, its child %d) in SelfAndChildren: %+v; want its figures read", pid, self, child, p)
		}
	}
	if p, ok := all[grandchild]; !ok || p.PPID != child {
		t.Fatalf("the grandchild %d in Table: %+v, %v; want it, with the child %d its parent", grandchild, p, ok, child)
	}
	others := 0
	for pid, p := range all {
		if pid == self || p.PPID == self {
			continue
		}
		if pid != grandchild {
			others++
		}
		if got, ok := near[pid]; ok && got.Born.Equal(p.Born) {
			t.Errorf("SelfAndChildren holds process %d, whose parent is %d and not this process, %d (the grandchild is %d)", pid, p.PPID, self, grandchild)
		}
	}
	if others == 0 {
		t.Error("Table lists no process but this one, its children and the grandchild, so no row shows that another is left out")
	}
	for pid, p := range near {
		if p.PID != pid || pid != self && p.PPID != self {
			t.Errorf("SelfAndChildren[%d] = %+v; want that pid, and this process, %d, its parent", pid, p, self)
		}
	}
}

// TestSelfAndChildrenHoldsAnEndedChildNotYetReapedWhereTableDoes: a child that has exited and is not
// yet reaped is in SelfAndChildren on macOS and Linux, as Table gives it, and in neither on Windows.
// Once reaped, it is in SelfAndChildren on no system, by its start.
//
// What it costs when this fails: a caller that looks for its unreaped children by it finds none, and
// they stay zombies for as long as the caller runs.
func TestSelfAndChildrenHoldsAnEndedChildNotYetReapedWhereTableDoes(t *testing.T) {
	t.Parallel()
	child, err := helping("exit-code", "0")
	if err != nil {
		t.Fatal(err)
	}
	reaped := false
	defer func() {
		if !reaped {
			_ = child.Wait()
		}
	}()
	pid := child.Process.Pid
	untilExited(t, pid)
	read := func() (inNear, inAll bool, p, want Proc) {
		near, err := SelfAndChildren()
		if err != nil {
			t.Fatal(err)
		}
		all, err := Table()
		if err != nil {
			t.Fatal(err)
		}
		p, inNear = near[pid]
		want, inAll = all[pid]
		return inNear, inAll, p, want
	}
	inNear, inAll, p, want := read()
	// macOS tells a process's exit before it is a zombie, and for that moment gives neither read of it.
	for until := time.Now().Add(goneWithin); !exitedIsNoProcess && (!inNear || !inAll) && time.Now().Before(until); time.Sleep(time.Millisecond) { //nolint:forbidigo // tests.isolation.6: nothing tells when the exiting child has become a zombie, so it is read until it is one, for goneWithin at most
		inNear, inAll, p, want = read()
	}
	switch {
	case exitedIsNoProcess && (inNear || inAll):
		t.Errorf("the exited child %d is in SelfAndChildren %v and in Table %v; want it in neither", pid, inNear, inAll)
	case !exitedIsNoProcess && (!inNear || !inAll || !sameProcess(p, want)):
		t.Errorf("the exited child %d, not reaped, in SelfAndChildren: %+v, %v; want it as Table gives it, %+v, %v", pid, p, inNear, want, inAll)
	}
	reaped = true
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	if inNear, _, now, _ := read(); inNear && (exitedIsNoProcess || now.Born.Equal(p.Born)) {
		t.Errorf("the reaped child %d is still in SelfAndChildren: %+v", pid, now)
	}
}
