package proc

import (
	"errors"
	"fmt"
	"os"
	"testing"
)

// TestAttachRefusesWhatItCannotReadAndSamplesNothing: Attach gives no Sampler, and an error, for a
// zero Every, an Every under SampleFloor and a negative Limit, each wrapping ErrRefused; for a reaped
// child's pid, 0 and -1, ErrNoProcess; and for PID 1 where it is another user's process and the test
// is not run as root, an error that wraps os.ErrPermission, where as root, or where PID 1 is this
// user's own, a Sampler whose Stop gives a sample. On Windows, where no process has pid 1, it is
// ErrNoProcess; on a system Sampling reads nothing on, a Sampling that would sample is refused
// wrapping ErrRefused and errors.ErrUnsupported.
//
// What it costs when this fails: hatch's peak --pid samples an app it may not read and gives the
// figures it was refused as 0, a peak too low with nothing to say so; or samples nothing, and
// reports no peak, where it should have refused.
func TestAttachRefusesWhatItCannotReadAndSamplesNothing(t *testing.T) {
	t.Parallel()
	every := Sampling{Every: SampleFloor}
	if !memoryReads {
		if a, err := Attach(os.Getpid(), every); a != nil || !errors.Is(err, ErrRefused) || !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("Attach where no figure is read: %v, %v; want no Sampler and ErrRefused with errors.ErrUnsupported", a, err)
		}
		return
	}
	for _, s := range []Sampling{{}, {Every: SampleFloor - 1}, {Every: SampleFloor, Limit: -1}} {
		if a, err := Attach(os.Getpid(), s); a != nil || !errors.Is(err, ErrRefused) {
			t.Errorf("Attach of this process with %+v: %v, %v; want no Sampler and ErrRefused", s, a, err)
		}
	}
	child, err := helping("exit-code", "0")
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	for _, pid := range []int{child.Process.Pid, 0, -1} {
		if a, err := Attach(pid, every); a != nil || !errors.Is(err, ErrNoProcess) {
			t.Errorf("Attach(%d), a pid no process has: %v, %v; want no Sampler and ErrNoProcess", pid, a, err)
		}
	}
	if hostGOOS() == "windows" {
		if a, err := Attach(1, every); a != nil || !errors.Is(err, ErrNoProcess) {
			t.Errorf("Attach(1) on Windows: %v, %v; want no Sampler and ErrNoProcess", a, err)
		}
		return
	}
	owner, euid := pid1Owner(t), os.Geteuid()
	a, err := Attach(1, every)
	if euid != 0 && owner != euid {
		premise := fmt.Sprintf("PID 1 is another user's (uid %d) to this one (euid %d), not root", owner, euid)
		if a != nil || !errors.Is(err, os.ErrPermission) {
			t.Fatalf("Attach(1), %s: %v, %v; want no Sampler and an error that wraps os.ErrPermission (a host that lets this user read another user's memory, by CAP_SYS_PTRACE, does not hold this premise)", premise, a, err)
		}
		t.Logf("premise held: %s; Attach(1) is refused: %v", premise, err)
		return
	}
	if err != nil {
		t.Fatalf("Attach(1) as root, or of this user's own PID 1: %v, want a Sampler", err)
	}
	if mem := a.Stop(); len(mem.Samples) == 0 {
		t.Errorf("Attach(1) as root, or of this user's own PID 1: Stop gave no sample, want the one Attach read")
	}
}
