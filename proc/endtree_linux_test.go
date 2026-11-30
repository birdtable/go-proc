package proc

import (
	"bufio"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: a stand-in proc root is a descriptor, as procOwn holds one
)

// TestEndsWholeOnlyARunCgroupTheCallerIsNotIn: the ending ends a cgroup whole only when it is a run's
// own, by the name proc gives one, and the caller is neither in it nor below it.
func TestEndsWholeOnlyARunCgroupTheCallerIsNotIn(t *testing.T) {
	t.Parallel()
	run := "/user.slice/app.slice/" + runName()
	for _, c := range []struct {
		own, p string
		want   bool
	}{
		{"/user.slice/app.slice/tests.scope", run, true},
		{run, run, false},            // the caller's own
		{run + "/inner", run, false}, // the caller is below it
		{"/user.slice/app.slice/tests.scope", "/user.slice/app.slice", false}, // not a run's
		{"/", "/user.slice/app.slice/proc-0123", false},                       // a name proc does not give
	} {
		if got := endsWhole(c.own, c.p); got != c.want {
			t.Errorf("endsWhole(%q, %q) = %v, want %v", c.own, c.p, got, c.want)
		}
	}
}

// TestEndTreeEndsAProcessWhoseLeaderExitedItsThreadAlone: a process of this test's group whose main
// thread exited alone, by the thread-only exit, while another thread runs on, reads Z in its stat; it
// is not dead, and EndTree of it sends it the end and it has ended once EndTree returns.
func TestEndTreeEndsAProcessWhoseLeaderExitedItsThreadAlone(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.Close() })
	c := &process{Path: exe, Args: []string{exe, helperMode + "leader-thread-exit", strconv.Itoa(os.Getpid())}, Stdout: w}
	err = startTestProcess(c)
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "ready\n" || err != nil {
		t.Fatalf("the helper's first line %q, %v", line, err)
	}
	pid := c.Process.Pid
	end, err := EndTree(pid, time.Second)
	if _, ok := signalledHas(end, pid); !ok || err != nil || stillRuns(t, pid, end.Signalled[0].Born) {
		t.Errorf("EndTree(%d) = %+v, %v; want the process whose leader exited its thread alone signalled and ended", pid, end, err)
	}
}

// TestProcessTableReadsBelowItsRootTheGroupAndWhetherEachHasExited: the ending's read of the
// system's processes, below a stand-in for the proc mount, holds each pid a folder of it names,
// with the parent, group and start time its stat gives; a dead task (X) is dead, and so is a zombie
// whose task folder holds itself alone, but not one whose folder holds another thread; a folder that
// is no pid, and a pid's folder that is a link out of the root, are none.
//
// What it costs when this fails: the ending signals a group it read from the wrong field, waits on
// a process that has exited or gives up on a leader whose threads run on, or lists the processes of
// a /proc other than the mount procOwn checked.
func TestProcessTableReadsBelowItsRootTheGroupAndWhetherEachHasExited(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	plant := func(dir, state string, pgid, born int, threads ...string) {
		t.Helper()
		stat := fmt.Sprintf("%s (a b) %s 1 %d 0 0 -1 0 0 0 0 0 1 2 0 0 20 0 1 0 %d 4096 3\n", filepath.Base(dir), state, pgid, born)
		for _, task := range threads {
			if err := os.MkdirAll(filepath.Join(dir, "task", task), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plant(filepath.Join(root, "7"), "S", 5, 100)
	plant(filepath.Join(root, "8"), "Z", 8, 200, "8")
	plant(filepath.Join(root, "9"), "Z", 9, 300, "9", "10")
	plant(filepath.Join(root, "11"), "X", 11, 400)
	plant(filepath.Join(root, "self"), "S", 13, 500)
	plant(filepath.Join(root, "007"), "S", 7, 600)
	plant(filepath.Join(outside, "12"), "S", 12, 700)
	if err := os.Symlink(filepath.Join(outside, "12"), filepath.Join(root, "12")); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	r := procRoot{fd: fd}
	defer r.close() //nolint:errcheck // a folder only read
	want := map[int]tabEntry{
		7: {ppid: 1, pgid: 5, born: 100}, 8: {ppid: 1, pgid: 8, born: 200, dead: true},
		9: {ppid: 1, pgid: 9, born: 300}, 11: {ppid: 1, pgid: 11, born: 400, dead: true},
	}
	if got, err := processTable(r); err != nil || !maps.Equal(got, want) {
		t.Errorf("processTable below a stand-in root = %v, %v; want %v", got, err, want)
	}
}
