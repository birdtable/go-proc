package proc

import (
	"bufio"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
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
	// A file, and no pipe: what the helper said before it ended is read with no wait for it.
	said, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = said.Close() })
	c := &process{Path: exe, Args: []string{exe, helperMode + "leader-thread-exit", strconv.Itoa(os.Getpid())}, Stdout: w, Stderr: said}
	err = startTestProcess(c)
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reap(c) })
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "ready\n" || err != nil {
		why, errRead := os.ReadFile(said.Name())
		t.Fatalf("the helper's first line %q, %v; its stderr %q, %v", line, err, why, errRead)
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
// is no pid is none, and that read has no error. A pid's folder that is a link out of the root, and a
// zombie whose task folder cannot be read, are in no read, and the read of the others comes with an
// errUnread: neither has been seen to have gone.
//
// What it costs when this fails: the ending signals a group it read from the wrong field, waits on
// a process that has exited or gives up on a leader whose threads run on, lists the processes of
// a /proc other than the mount procOwn checked, or takes a process it could not read for one that
// has ended.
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
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	r := procRoot{fd: fd}
	defer r.close()
	want := map[int]tabEntry{
		7: {ppid: 1, pgid: 5, born: 100}, 8: {ppid: 1, pgid: 8, born: 200, dead: true},
		9: {ppid: 1, pgid: 9, born: 300}, 11: {ppid: 1, pgid: 11, born: 400, dead: true},
	}
	if got, err := processTable(r); err != nil || !maps.Equal(got, want) {
		t.Errorf("processTable below a stand-in root = %v, %v; want %v", got, err, want)
	}
	plant(filepath.Join(outside, "12"), "S", 12, 700)
	if err := os.Symlink(filepath.Join(outside, "12"), filepath.Join(root, "12")); err != nil {
		t.Fatal(err)
	}
	if got, err := processTable(r); !errors.Is(err, errUnread) || !maps.Equal(got, want) {
		t.Errorf("processTable with a pid's folder that is a link out of the root = %v, %v; want %v and errUnread", got, err, want)
	}
	if err := os.Remove(filepath.Join(root, "12")); err != nil {
		t.Fatal(err)
	}
	plant(filepath.Join(root, "13"), "Z", 13, 800)
	if err := os.WriteFile(filepath.Join(root, "13", "task"), nil, 0o600); err != nil { // a file: listing it fails, and not as gone
		t.Fatal(err)
	}
	if got, err := processTable(r); !errors.Is(err, errUnread) || !maps.Equal(got, want) {
		t.Errorf("processTable with a zombie whose task folder cannot be read = %v, %v; want %v and errUnread", got, err, want)
	}
}

// TestForegroundsEndHasAProgramNoReadHeldInAlive: Foreground's end of a tree whose leader no read of
// the processes could read, its folder a link out of the stand-in root, sends nothing and has the leader in
// Alive, which is Left, with the read's error.
//
// What it costs when this fails: Foreground says that nothing was left of a tree it never saw.
func TestForegroundsEndHasAProgramNoReadHeldInAlive(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "12")); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	r := procRoot{fd: fd}
	defer r.close()
	signal, all := recorded()
	end, err := foreRef{r: r, pid: 12, born: 700, kill: signal, missed: &endMissed{}}.end(false, 0, 10*killPause, nil)
	if !errors.Is(err, errUnread) || !slices.Equal(end.Alive, []TreeProcess{{12, 700}}) || len(*all) != 0 {
		t.Errorf("the end = %+v, %v, with %v sent; want process 12 in Alive, errUnread and nothing sent", end, err, *all)
	}
}
