package proc

import (
	"errors"
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the test reads the exit code of the process by the handle Attach holds, by the call Windows reads it with
)

// TestAnAttachedSamplerHoldsAQueryHandleFromAttachToStop: on Windows, Attach holds its process by a
// handle opened, through the package's seam, with PROCESS_QUERY_LIMITED_INFORMATION alone and
// bInheritHandle false: the handle is open, not inheritable, and reads the process's exit code as
// still active, at each tick a Sampler of a hog-tree hands on, and is released at Stop, once, and
// not again at a second Stop. An open that
// Windows refuses with ERROR_ACCESS_DENIED gives no hold and an error that wraps os.ErrPermission,
// and one it refuses with ERROR_INVALID_PARAMETER, a pid no process has, ErrNoProcess.
//
// What it costs when this fails: a Sampler holds a handle of an app after it is done with it, and
// a long caller leaks one per app it sampled; or a child the caller starts inherits a handle of
// the app attached, or the handle may do more than query it; or a pid Windows gave again is sampled as the one
// attached, as a pid alone does not keep it; or an app Windows will not let the caller open reads
// as one that is not there.
func TestAnAttachedSamplerHoldsAQueryHandleFromAttachToStop(t *testing.T) {
	t.Parallel()
	for _, r := range []struct {
		refusal, want error
	}{
		{windows.ERROR_ACCESS_DENIED, os.ErrPermission},
		{windows.ERROR_INVALID_PARAMETER, ErrNoProcess},
	} {
		h, err := holdBy(4, func(access uint32, inherit bool, pid uint32) (windows.Handle, error) {
			if access != windows.PROCESS_QUERY_LIMITED_INFORMATION || inherit || pid != 4 {
				t.Errorf("holdBy opened pid %d with access %#x, inherit %v; want pid 4, PROCESS_QUERY_LIMITED_INFORMATION alone, not inherited", pid, access, inherit)
			}
			return 0, r.refusal
		})
		if h != nil || !errors.Is(err, r.want) {
			t.Errorf("an open Windows refuses with %v: %v, %v; want no hold and %v", r.refusal, h, err, r.want)
		}
	}
	tree, _ := hogTreeOf(t)
	root := tree.Process.Pid
	var held *countedHold
	ticks := 0
	a, err := attach(root, Sampling{Every: SampleFloor}, attachSeams{hold: func(pid int) (startHold, error) {
		h, err := holdBy(pid, func(access uint32, inherit bool, pid uint32) (windows.Handle, error) {
			if access != windows.PROCESS_QUERY_LIMITED_INFORMATION || inherit {
				t.Errorf("Attach opened its process with access %#x, inherit %v; want PROCESS_QUERY_LIMITED_INFORMATION alone, not inherited", access, inherit)
			}
			h, err := windows.OpenProcess(access, inherit, pid)
			if err == nil {
				var code uint32
				if err := windows.GetExitCodeProcess(h, &code); err != nil || code != stillActive {
					t.Errorf("the handle Attach opened reads exit code %d, %v, want it still active", code, err)
				}
			}
			return h, err
		})
		if err != nil {
			return nil, err
		}
		held = &countedHold{startHold: h}
		return held, nil
	}, ticked: func(MemorySample) {
		h := windows.Handle(held.startHold.(handleHold))
		var code uint32
		if err := windows.GetExitCodeProcess(h, &code); err != nil || code != stillActive || held.released != 0 {
			t.Errorf("at tick %d the hold reads exit code %d, %v, released %d times; want it open, still active, and not released", ticks, code, err, held.released)
		}
		if flags, err := handleFlags(h); err != nil || flags&windows.HANDLE_FLAG_INHERIT != 0 {
			t.Errorf("at tick %d the hold's handle flags are %#x, %v; want it not inheritable", ticks, flags, err)
		}
		ticks++
	}})
	if err != nil {
		t.Fatalf("Attach of the hog-tree %d: %v", root, err)
	}
	if held.released != 0 {
		t.Errorf("the hold was released %d times before Stop, want none", held.released)
	}
	a.Stop()
	a.Stop()
	if held.released != 1 || ticks == 0 {
		t.Errorf("after two Stops the hold was released %d times, %d ticks handed on; want once, and at least the first tick", held.released, ticks)
	}
}

// countedHold is a startHold that counts its releases.
type countedHold struct {
	startHold
	released int
}

func (h *countedHold) release() error {
	h.released++
	return h.startHold.release()
}

// handleFlags is h's flags, as GetHandleInformation reads them: x/sys/windows has no wrapper of it.
func handleFlags(h windows.Handle) (uint32, error) {
	var flags uint32
	r, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetHandleInformation").Call(uintptr(h), uintptr(unsafe.Pointer(&flags))) //nolint:gosec // G103: the call fills the flags Windows reads, by their address
	if r == 0 {
		return 0, err
	}
	return flags, nil
}
