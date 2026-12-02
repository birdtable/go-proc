package proc

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestTableHoldsThisProcessWithItsParentAndStart: Table holds this test binary, its PPID
// os.Getppid() and its Born Equal to StartOf's, a start in the past hour by its Time, and a resident
// set read; on a system Table does not read, Table and StartOf are each an error that wraps
// errors.ErrUnsupported, and no table.
//
// What it costs when this fails: a caller that walks a tree by Table loses a process's parent, or
// reads one start by Table and another by StartOf, and takes a process for one that ended and gave
// its pid away.
func TestTableHoldsThisProcessWithItsParentAndStart(t *testing.T) {
	t.Parallel()
	procs, err := Table()
	born, errB := StartOf(os.Getpid())
	if !tableHere {
		if !errors.Is(err, errors.ErrUnsupported) || procs != nil || !errors.Is(errB, errors.ErrUnsupported) {
			t.Errorf("Table and StartOf where no table is read: %v and %v, %d processes; want errors.ErrUnsupported and none", err, errB, len(procs))
		}
		return
	}
	if err != nil || errB != nil {
		t.Fatalf("Table: %v; StartOf(this process): %v", err, errB)
	}
	me, ok := procs[os.Getpid()]
	if !ok {
		t.Fatalf("Table holds %d processes, and not this one, %d", len(procs), os.Getpid())
	}
	if me.PID != os.Getpid() || me.PPID != os.Getppid() || !me.Born.Equal(born) {
		t.Errorf("this process in Table: %+v; want PID %d, PPID %d and a Born Equal to StartOf's, %+v", me, os.Getpid(), os.Getppid(), born)
	}
	if at := me.Born.Time(); at.After(time.Now().Add(2*time.Second)) || at.Before(time.Now().Add(-time.Hour)) {
		t.Errorf("this process's start by Table is %v, want one in the past hour", at)
	}
	if !me.ResidentRead || me.Resident <= 0 || !me.CPURead || me.CPU < 0 || me.Name == "" {
		t.Errorf("this process in Table: Resident %d (%v), CPU %v (%v), Name %q; want a resident set, a CPU time and a name read", me.Resident, me.ResidentRead, me.CPU, me.CPURead, me.Name)
	}
}

// TestStartOfAReapedChildIsErrNoProcess: StartOf of a helper that was started, waited for and
// reaped is ErrNoProcess, as are StartOf of 0 and of -1; on a system Table does not read it is an
// error that wraps errors.ErrUnsupported.
//
// What it costs when this fails: a caller that asks whether a process it recorded still runs is
// told it does, or reads the start of whatever took the pid as its own.
func TestStartOfAReapedChildIsErrNoProcess(t *testing.T) {
	t.Parallel()
	child, err := helping("exit-code", "0")
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	for _, pid := range []int{child.Process.Pid, 0, -1} {
		b, err := StartOf(pid)
		switch {
		case !tableHere && !errors.Is(err, errors.ErrUnsupported):
			t.Errorf("StartOf(%d) where no table is read: %+v, %v; want errors.ErrUnsupported", pid, b, err)
		case tableHere && !errors.Is(err, ErrNoProcess):
			t.Errorf("StartOf(%d), a pid no process has: %+v, %v; want ErrNoProcess", pid, b, err)
		}
	}
}

// TestFootprintOfAnotherUsersProcessIsAnErrorNotZero: Footprint(1) is an error with no figure where
// PID 1 is another user's process and the test is not run as root, and a figure above 0 where the
// test runs as root or PID 1 is this user's own: in a pid namespace of the run's own, as task
// namespace runs proc's tests, PID 1 is the run's own init. Which premise held is read first, by
// PID 1's owner, logged on a pass and named in a failure. On Windows, where no process has pid 1,
// it is ErrNoProcess; on a system Sampling reads nothing on, an error that wraps
// errors.ErrUnsupported.
//
// What it costs when this fails: a caller that sums the footprints of a set of processes counts a
// figure it was refused as 0 bytes, and the total reads as lower than it is with nothing to say so.
func TestFootprintOfAnotherUsersProcessIsAnErrorNotZero(t *testing.T) {
	t.Parallel()
	n, kind, err := Footprint(1)
	switch {
	case !memoryReads:
		if !errors.Is(err, errors.ErrUnsupported) || n != 0 {
			t.Errorf("Footprint(1) where no footprint is read: %d, %v; want errors.ErrUnsupported", n, err)
		}
	case hostGOOS() == "windows":
		if !errors.Is(err, ErrNoProcess) || n != 0 {
			t.Errorf("Footprint(1) on Windows: %d %q, %v; want ErrNoProcess", n, kind, err)
		}
	default:
		owner, euid := pid1Owner(t), os.Geteuid()
		var premise string
		switch {
		case euid == 0:
			premise = fmt.Sprintf("this test runs as root, and PID 1 is uid %d's", owner)
		case owner == euid:
			premise = fmt.Sprintf("PID 1 is this user's own (uid %d), as a pid namespace's own init is", owner)
		default:
			premise = fmt.Sprintf("PID 1 is another user's (uid %d) to this one (euid %d), not root", owner, euid)
			if !errors.Is(err, os.ErrPermission) || n != 0 || kind != "" {
				t.Fatalf("Footprint(1), %s: %d %q, %v; want an error that wraps os.ErrPermission, and no figure (a host that lets this user read another user's memory, by CAP_SYS_PTRACE, does not hold this premise)", premise, n, kind, err)
			}
			t.Logf("premise held: %s; Footprint(1) is refused: %v", premise, err)
			return
		}
		if err != nil || n <= 0 || kind != footprintHere {
			t.Fatalf("Footprint(1), %s: %d %q, %v; want a figure above 0, %q", premise, n, kind, err, footprintHere)
		}
		t.Logf("premise held: %s; Footprint(1) is %d %q", premise, n, kind)
	}
}

// TestFootprintOfThisProcessIsTheSystemsOwnFigure: Footprint of this test binary is, on Linux, of
// kind "pss" and within 10% of the span of the Pss of /proc/self/smaps_rollup read just before it
// and just after; on macOS of kind "phys-footprint", and on Windows "private", and above 0; on a
// system Sampling reads nothing on, an error that wraps errors.ErrUnsupported. The row runs alone: a
// parallel test that allocates and frees moves this process's Pss up and down between two reads, and
// a span of two reads holds no figure taken between them once the figure moves both ways. Run
// alone, what is left to move it is a collection returning pages, which moves it one way, so the
// figure is held to the span of the two reads, not to one of them.
//
// What it costs when this fails: a caller that compares Footprint with what the system's own tools
// show reads another figure under the same name, or a figure off by a unit.
func TestFootprintOfThisProcessIsTheSystemsOwnFigure(t *testing.T) { //nolint:paralleltest // serial: this process's Pss, which every parallel test moves as it allocates and frees
	linux := memoryReads && hostGOOS() == "linux"
	var before int64
	if linux {
		before = selfPss(t)
	}
	n, kind, err := Footprint(os.Getpid())
	want := map[string]FootprintKind{"darwin": FootprintPhys, "linux": FootprintPSS, "windows": FootprintPrivate}[hostGOOS()]
	switch {
	case !memoryReads:
		if !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("Footprint where no footprint is read: %d, %v; want errors.ErrUnsupported", n, err)
		}
		return
	case err != nil || kind != want || n <= 0:
		t.Fatalf("Footprint(this process): %d %q, %v; want a figure above 0 of kind %q", n, kind, err, want)
	case !linux:
		return
	}
	after := selfPss(t)
	if lo, hi := min(before, after), max(before, after); 10*n < 9*lo || 10*n > 11*hi {
		t.Errorf("Footprint(this process) %d, smaps_rollup's Pss %d just before and %d just after: want it within 10%% of that span", n, before, after)
	}
}

// selfPss is this process's Pss, in bytes, as /proc/self/smaps_rollup gives it in kB.
func selfPss(t *testing.T) int64 {
	t.Helper()
	b, err := os.ReadFile("/proc/self/smaps_rollup")
	if err != nil {
		t.Fatal(err)
	}
	for line := range bytes.Lines(b) {
		if f := strings.Fields(string(line)); len(f) == 3 && f[0] == "Pss:" {
			kb, err := strconv.ParseInt(f[1], 10, 64)
			if err != nil {
				t.Fatalf("smaps_rollup's Pss line %q: %v", line, err)
			}
			return kb * 1024
		}
	}
	t.Fatalf("smaps_rollup holds no Pss line: %q", b)
	return 0
}
