package proc

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the test reads the exit code of the process by the handle Attach holds, by the call Windows reads it with
)

// TestAnAttachedSamplerHoldsAQueryHandleFromAttachToStop: on Windows, Attach holds its process by a
// handle opened for PROCESS_QUERY_LIMITED_INFORMATION alone, through the package's seam: the
// handle is open, and reads the process's exit code as still active, at each tick a Sampler of a
// hog-tree hands on, and is released at Stop, once, and not again at a second Stop. An open that
// Windows refuses with ERROR_ACCESS_DENIED gives no hold and an error that wraps os.ErrPermission,
// and one it refuses with ERROR_INVALID_PARAMETER, a pid no process has, ErrNoProcess.
//
// What it costs when this fails: a Sampler holds a handle of an app after it is done with it, and
// a long caller leaks one per app it sampled; or a pid Windows gave again is sampled as the one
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
		h, err := holdBy(4, func(pid uint32) (windows.Handle, error) {
			if pid != 4 {
				t.Errorf("holdBy opened pid %d, want 4", pid)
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
	a, err := attach(root, Sampling{Every: SampleFloor}, func(pid int) (startHold, error) {
		h, err := holdBy(pid, func(pid uint32) (windows.Handle, error) {
			h, err := openQuery(pid)
			if err == nil {
				var code uint32
				if err := windows.GetExitCodeProcess(h, &code); err != nil || code != stillActive {
					t.Errorf("the handle openQuery gave reads exit code %d, %v, want it still active", code, err)
				}
			}
			return h, err
		})
		if err != nil {
			return nil, err
		}
		held = &countedHold{startHold: h}
		return held, nil
	}, func(MemorySample) {
		var code uint32
		if err := windows.GetExitCodeProcess(windows.Handle(held.startHold.(handleHold)), &code); err != nil || code != stillActive || held.released != 0 {
			t.Errorf("at tick %d the hold reads exit code %d, %v, released %d times; want it open, still active, and not released", ticks, code, err, held.released)
		}
		ticks++
	})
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
