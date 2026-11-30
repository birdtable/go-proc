package proc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestSamplingIsRefusedBelowItsFloorAndWithoutAFigureAndStartsNothing: an Every under SampleFloor,
// and a negative Limit, are each refused, wrapping ErrRefused, with Code -1, before anything
// starts; on a system that gives no per-process figure every Sampling is, wrapping ErrNotHeld and
// errors.ErrUnsupported too. A zero Sampling is no Sampling, and runs.
//
// What it costs when this fails: a caller that samples every millisecond lists every process of the
// machine a thousand times a second for its run; or a system with no figure gives a Memory of
// nothing, which reads as a run that held nothing.
func TestSamplingIsRefusedBelowItsFloorAndWithoutAFigureAndStartsNothing(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name string
		s    Sampling
	}{
		{"an Every under SampleFloor", Sampling{Every: SampleFloor - time.Nanosecond}},
		{"a negative Limit", Sampling{Every: SampleFloor, Limit: -1}},
	}
	for _, r := range rows {
		mark := filepath.Join(t.TempDir(), "started")
		c := helperCmd(t, "touch", mark)
		c.Memory = r.s
		res, err := Run(t.Context(), c)
		switch {
		case !errors.Is(err, ErrRefused) || res.Code != -1:
			t.Errorf("%s: %v, Code %d, want ErrRefused and Code -1", r.name, err, res.Code)
		case !memoryReads && (!errors.Is(err, ErrNotHeld) || !errors.Is(err, errors.ErrUnsupported)):
			t.Errorf("%s, on a system with no figure: %v, want ErrNotHeld and errors.ErrUnsupported", r.name, err)
		}
		if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: the helper started (%v), want nothing started", r.name, err)
		}
	}
	mark := filepath.Join(t.TempDir(), "started")
	c := helperCmd(t, "touch", mark)
	c.Memory = Sampling{Limit: 1}
	if res, err := Run(t.Context(), c); err != nil || res.Code != 0 || len(res.Memory.Samples) != 0 {
		t.Fatalf("a zero Every: %v, Code %d, %d samples, want a run and none", err, res.Code, len(res.Memory.Samples))
	}
	if _, err := os.Stat(mark); err != nil {
		t.Errorf("a zero Every made no file: %v", err)
	}
}

// TestDisclaimIsRefusedOffMacOSAndWithoutItsPrivateFunction: a run with Disclaim, where the lookup
// of responsibility_spawnattrs_setdisclaim finds nothing, as on a macOS that withdrew it, is refused
// before anything starts, wrapping ErrRefused, ErrNotHeld and errors.ErrUnsupported, with Code -1; on
// every system but macOS it is refused so whatever the lookup finds.
//
// What it costs when this fails: a macOS update that takes the function away fails every
// Disclaim run in the shim, after the start, as a code 127 the caller reads as the program's; or a
// Linux caller believes its program was made its own responsible process.
func TestDisclaimIsRefusedOffMacOSAndWithoutItsPrivateFunction(t *testing.T) {
	t.Parallel()
	for _, found := range []uintptr{0, 1} {
		if found != 0 && disclaimHere {
			continue
		}
		mark := filepath.Join(t.TempDir(), "started")
		c := helperCmd(t, "touch", mark)
		c.Disclaim = true
		c.seam = &seams{symbol: func(string) uintptr { return found }}
		res, err := Run(t.Context(), c)
		if !errors.Is(err, ErrRefused) || !errors.Is(err, ErrNotHeld) || !errors.Is(err, errors.ErrUnsupported) || res.Code != -1 {
			t.Errorf("Disclaim, the lookup finding %d: %v, Code %d, want ErrRefused, ErrNotHeld, errors.ErrUnsupported and Code -1", found, err, res.Code)
		}
		if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Disclaim, the lookup finding %d: the helper started (%v), want nothing started", found, err)
		}
	}
}
