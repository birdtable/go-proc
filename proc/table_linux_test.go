package proc

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// TestStartOfTicksAreStatsTwentySecondField: StartOf of this test binary and of pid 1 gives Ticks,
// and true, equal to the twenty-second field of its /proc/<pid>/stat, as Table's Born does.
//
// What it costs when this fails: a caller that matches a process by its start against what ps or
// another reader of /proc gives finds another, and takes the process for one that took its pid.
func TestStartOfTicksAreStatsTwentySecondField(t *testing.T) {
	t.Parallel()
	procs, err := Table()
	if err != nil {
		t.Fatal(err)
	}
	for _, pid := range []int{os.Getpid(), 1} {
		born, err := StartOf(pid)
		if err != nil {
			t.Fatalf("StartOf(%d): %v", pid, err)
		}
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			t.Fatal(err)
		}
		fields := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
		if len(fields) < 20 {
			t.Fatalf("the stat of %d: %q", pid, b)
		}
		want, err := strconv.ParseUint(fields[19], 10, 64)
		if err != nil {
			t.Fatalf("the stat of %d: %q: %v", pid, b, err)
		}
		ticks, ok := born.Ticks()
		listed, listedOK := procs[pid].Born.Ticks()
		if !ok || ticks != want || !listedOK || listed != want {
			t.Errorf("StartOf(%d).Ticks() = %d, %v, and Table's %d, %v; want stat's twenty-second field, %d", pid, ticks, ok, listed, listedOK, want)
		}
	}
}

// TestTableLeavesOutAProcessWhoseStatItIsRefused: Table's listing, each stat read by a stand-in,
// leaves out a process whose stat is refused with EACCES or EPERM, as hidepid=noaccess refuses
// another user's, and one gone, and holds the rest; a failure of any other kind fails the table.
//
// What it costs when this fails: on a system that mounts /proc with hidepid=noaccess, as hardened
// hosts do, Table fails for every caller but root, where it should give the caller's own processes.
func TestTableLeavesOutAProcessWhoseStatItIsRefused(t *testing.T) {
	t.Parallel()
	odd := errors.New("an odd failure")
	read := func(pid int) (Proc, error) {
		switch pid {
		case 2:
			return Proc{}, &fs.PathError{Op: "open", Path: "2/stat", Err: syscall.EACCES}
		case 3:
			return Proc{}, &fs.PathError{Op: "open", Path: "3/stat", Err: syscall.EPERM}
		case 4:
			return Proc{}, errNoProcess
		case 5:
			return Proc{}, odd
		}
		return Proc{PID: pid}, nil
	}
	procs, err := tableOf(pidNames([]string{"self", "0", "1", "2", "3", "4", "6"}), read)
	if _, one := procs[1]; err != nil || len(procs) != 2 || !one || procs[6].PID != 6 {
		t.Errorf("Table with pids 2 and 3 refused and 4 gone: %v, %v; want pids 1 and 6 alone, and no error", procs, err)
	}
	if procs, err := tableOf([]int{1, 5}, read); !errors.Is(err, odd) || procs != nil {
		t.Errorf("Table with pid 5's stat failing otherwise: %v, %v; want that failure and no table", procs, err)
	}
}

// pid1Owner is the uid that owns PID 1, by /proc/1, as this process's pid and user namespaces see
// it: in a pid namespace of the run's own, as task namespace makes, PID 1 is the run's own init,
// and its owner is this user.
func pid1Owner(t *testing.T) int {
	t.Helper()
	fi, err := os.Stat("/proc/1")
	if err != nil {
		t.Fatalf("PID 1's owner, by /proc/1: %v", err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("PID 1's owner: /proc/1 gives %T, not a syscall.Stat_t", fi.Sys())
	}
	return int(st.Uid)
}
