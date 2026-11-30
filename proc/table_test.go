package proc

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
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
	if me.Resident <= 0 || me.CPU < 0 || me.Name == "" {
		t.Errorf("this process in Table: Resident %d, CPU %v, Name %q; want a resident set, a CPU time and a name read", me.Resident, me.CPU, me.Name)
	}
}

// TestTableNamesAChildButNoneOfItsArguments: a helper started with the argument "secret-" and 16
// random hex digits is in Table, by its pid, with this process its parent and a Born Equal to
// StartOf's; and that argument is in none of the fields of any process of the Table.
//
// What it costs when this fails: a caller that logs its machine's processes by Table writes a
// token another program was handed on its command line into the log.
func TestTableNamesAChildButNoneOfItsArguments(t *testing.T) {
	t.Parallel()
	if !tableHere {
		return // TestTableHoldsThisProcessWithItsParentAndStart holds the refusal
	}
	var digits [8]byte
	_, _ = rand.Read(digits[:]) // crypto/rand's Read never fails, as its doc says
	secret := "secret-" + hex.EncodeToString(digits[:])
	child, err := helping("hold", secret)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	}()
	procs, err := Table()
	if err != nil {
		t.Fatal(err)
	}
	born, err := StartOf(child.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := procs[child.Process.Pid]
	if !ok || p.PPID != os.Getpid() || !p.Born.Equal(born) {
		t.Errorf("the helper %d in Table: %+v, %v; want it, with PPID %d and a Born Equal to %+v", child.Process.Pid, p, ok, os.Getpid(), born)
	}
	for pid, q := range procs {
		if strings.Contains(fmt.Sprintf("%#v", q), secret) {
			t.Errorf("process %d in Table holds the helper's argument: %#v", pid, q)
		}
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

// TestFootprintOfAnotherUsersProcessIsAnErrorNotZero: Footprint(1), pid 1 another user's process
// to a test not run as root, is an error with no figure; run as root, it is a figure above 0. On
// Windows, where no process has pid 1, it is ErrNoProcess; on a system Sampling reads nothing on,
// an error that wraps errors.ErrUnsupported.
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
	case os.Geteuid() == 0:
		if err != nil || n <= 0 || kind != footprintHere {
			t.Errorf("Footprint(1) as root: %d %q, %v; want a figure above 0, %q", n, kind, err, footprintHere)
		}
	default:
		if !errors.Is(err, os.ErrPermission) || n != 0 || kind != "" {
			t.Errorf("Footprint(1), another user's process: %d %q, %v; want an error that wraps os.ErrPermission, and no figure", n, kind, err)
		}
	}
}

// TestFootprintOfThisProcessIsTheSystemsOwnFigure: Footprint of this test binary is, on Linux, of
// kind "pss" and within 10% of the Pss of /proc/self/smaps_rollup read just after; on macOS of kind
// "phys-footprint", and on Windows "private", and above 0; on a system Sampling reads nothing on, an
// error that wraps errors.ErrUnsupported.
//
// What it costs when this fails: a caller that compares Footprint with what the system's own tools
// show reads another figure under the same name, or a figure off by a unit.
func TestFootprintOfThisProcessIsTheSystemsOwnFigure(t *testing.T) {
	t.Parallel()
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
	case hostGOOS() != "linux":
		return
	}
	b, err := os.ReadFile("/proc/self/smaps_rollup")
	if err != nil {
		t.Fatal(err)
	}
	var pss int64 = -1
	for line := range bytes.Lines(b) {
		if f := strings.Fields(string(line)); len(f) == 3 && f[0] == "Pss:" {
			kb, err := strconv.ParseInt(f[1], 10, 64)
			if err != nil {
				t.Fatalf("smaps_rollup's Pss line %q: %v", line, err)
			}
			pss = kb * 1024
		}
	}
	if 10*n < 9*pss || 10*n > 11*pss {
		t.Errorf("Footprint(this process) %d, smaps_rollup's Pss just after %d: want them within 10%%", n, pss)
	}
}
