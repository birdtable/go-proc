package proc

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a process's priority class is read by GetPriorityClass, which x/sys alone calls
)

// ownPriority is this process's priority class.
func ownPriority() (int, error) {
	class, err := windows.GetPriorityClass(windows.CurrentProcess())
	return int(class), err
}

// lowPriority is the class a PriorityLow program of a caller of class caller is given: below
// normal, or idle for an idle caller.
func lowPriority(caller int) int {
	if caller == windows.IDLE_PRIORITY_CLASS {
		return caller
	}
	return windows.BELOW_NORMAL_PRIORITY_CLASS
}

// ordinaryPriority is the system's ordinary priority, as ownPriority reads it, and resetRaises
// whether a PriorityReset start gives it to a tree of a caller below it: here it does, by the class
// the leader is made in. lowestPriority is the lowest class, which any caller may set on itself.
const (
	ordinaryPriority = windows.NORMAL_PRIORITY_CLASS
	resetRaises      = true
	lowestPriority   = windows.IDLE_PRIORITY_CLASS
)

// setOwnPriority sets this process's priority class to class.
func setOwnPriority(class int) error {
	if err := windows.SetPriorityClass(windows.CurrentProcess(), uint32(class)); err != nil {
		return fmt.Errorf("SetPriorityClass: %w", err)
	}
	return nil
}

// TestALowStartIsBelowNormalAndNeverAboveAnIdleCaller: a PriorityLow run made by a caller of normal
// class gives its program and the program's child BELOW_NORMAL_PRIORITY_CLASS, and one made by an
// idle caller gives them IDLE_PRIORITY_CLASS, each read back from inside. The caller is a helper
// that sets its own class first, so the row holds whatever class the test itself runs at: a caller
// already below normal passes its class to a child that is given none.
//
// What it costs when this fails: a background run is made at its caller's normal class, which a
// test binary run below normal would never see, as every child inherits that class whatever Run
// asks; or an idle caller's run is raised to below normal, above the caller that asked to lower it.
func TestALowStartIsBelowNormalAndNeverAboveAnIdleCaller(t *testing.T) {
	t.Parallel()
	for caller, want := range map[int]int{windows.NORMAL_PRIORITY_CLASS: windows.BELOW_NORMAL_PRIORITY_CLASS, windows.IDLE_PRIORITY_CLASS: windows.IDLE_PRIORITY_CLASS} {
		from := strconv.Itoa(caller)
		// A run, then a Foreground (Fore.Priority), each made by the caller.
		for _, c := range []Cmd{helperCmd(t, "priority-from", from), helperCmd(t, "fore-priority", strconv.Itoa(int(PriorityLow)), from)} {
			res, err := Run(t.Context(), c)
			if line := fmt.Sprintf("self %d\nchild %d\n", want, want); err != nil || res.Code != 0 || string(res.Stdout) != line {
				t.Errorf("a PriorityLow start by %s from a caller of class %#x: %v, Code %d, stdout %q, stderr %q; want %q", c.Args[0], caller, err, res.Code, res.Stdout, res.Stderr, line)
			}
		}
	}
}

// TestAResetTreeInAJobThatHoldsItsClassIsRefused: a caller in a job that limits its processes to
// BELOW_NORMAL_PRIORITY_CLASS starts a tree with PriorityReset. Windows makes the leader and puts it
// in the job's class in silence; the start is refused with an error that wraps ErrRefused and
// ErrNotHeld, gives no tree, and the leader has written nothing and ended, as the read of its output
// comes to its end. With PriorityNormal the same caller's tree runs, in the job's class.
//
// What it costs when this fails: a caller that asked for the ordinary priority gets a tree below it
// for its whole life, and is told it holds.
func TestAResetTreeInAJobThatHoldsItsClassIsRefused(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	job, err := killingJob("a job that holds its class", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(job) })
	const held = windows.BELOW_NORMAL_PRIORITY_CLASS
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS
	info.BasicLimitInformation.PriorityClass = held
	if err := setJob(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil { //nolint:gosec // G103: the job call takes the struct Windows defines, by its address and size
		t.Fatal(err)
	}
	for tree, want := range map[Priority]string{PriorityReset: "refused\n", PriorityNormal: fmt.Sprintf("self %d\nchild %d\n", held, held)} {
		r, w, err := pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		caller := exec.Command(exe, helperMode+"priority-tree", strconv.Itoa(int(tree)), strconv.Itoa(held)) //nolint:gosec,noctx // the test binary itself, as a helper, in a job that ends it with the test
		caller.Env, caller.Stdout, caller.Stderr = Bare("GORACE"), w, w
		err = startInJob(caller, job)
		_ = w.Close()
		if err != nil {
			t.Fatal(err)
		}
		var out []byte
		within(t, "reading what the caller and its tree wrote", func() { out, err = io.ReadAll(r) })
		if waited := caller.Wait(); err != nil || waited != nil || string(out) != want {
			t.Errorf("Detached.Priority %d in the job: %q, %v, the caller's exit %v; want %q", tree, out, err, waited, want)
		}
	}
}
