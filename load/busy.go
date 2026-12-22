package load

import (
	"context"
	"fmt"
	"time"
)

// BusyReading is how busy the machine's CPUs were over the window of a Busy.
type BusyReading struct {
	// Busy is the CPUs' worth of time spent on anything but idling, from 0, all of them idle, to
	// CPUs, none of them idle: 2.5 is two and a half CPUs busy for the whole window.
	Busy float64
	// CPUs is the processors the counters cover, which are all the machine has active. It is
	// Online's count, not the runtime.NumCPU() of Reading.CPUs, which an affinity makes fewer.
	CPUs int
}

// minWindow is the shortest window Busy reads, about six of the counters' steps: each was seen to move
// by 15.625 ms at the least. A window of fewer reads the steps and not the load.
const minWindow = 100 * time.Millisecond

// Busy is how many CPUs' worth of time the machine's processors spent busy over window, on Windows,
// which keeps no load average for Read to give. It reads GetSystemTimes, waits window, reads it again
// and gives what moved, so it takes as long as window. It starts no program.
//
// It is not a load average. It stops at CPUs, where a load goes on rising with what waits for one, so
// it is never above the CPU count, and a limit set for a load says nothing of it. Compare it with a
// share of CPUs of your own choice, such as r.Busy > 0.9*float64(r.CPUs). It counts this process's own
// work too, where that runs in the window.
//
// Every error comes with the zero BusyReading. On every other system it matches
// errors.ErrUnsupported: Read is the figure there. So it does on a PC of more than one processor
// group, as one of more than 64 processors has, since GetSystemTimes gives one group's times there.
// A window under 100 milliseconds is refused. When ctx ends first, before the call or in the window,
// the error wraps its cause. Counters that went back, did not move, or give a figure outside 0 to CPUs
// are an error, never a figure made to fit, as is a count of CPUs that changed in the window.
func Busy(ctx context.Context, window time.Duration) (BusyReading, error) {
	r, err := busyOver(ctx, window)
	if err != nil {
		return BusyReading{}, fmt.Errorf("load: CPUs busy: %w", err)
	}
	return r, nil
}

// busyOver is Busy. The first sample goes before the window is judged, so a system with no counters
// says so whatever the window.
func busyOver(ctx context.Context, window time.Duration) (BusyReading, error) {
	before, err := sample()
	if err != nil {
		return BusyReading{}, err
	}
	if window < minWindow {
		return BusyReading{}, fmt.Errorf("a window of %v is under the %v the counters need", window, minWindow)
	}
	timer := time.NewTimer(window)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return BusyReading{}, fmt.Errorf("the ctx ended before the window did: %w", context.Cause(ctx))
	case <-timer.C:
	}
	after, err := sample()
	if err != nil {
		return BusyReading{}, err
	}
	return moved(before, after)
}

// cpuTimes is one sample of the system's counters: the time every processor has spent idle, in the
// kernel, idle time included, and in user mode, in one unit, and the number of those processors.
type cpuTimes struct {
	idle, kernel, user uint64
	cpus               int
}

// moved is the reading of two samples: of the time that passed on every processor, the share that was
// not idle, times their number.
func moved(a, b cpuTimes) (BusyReading, error) {
	if a.cpus != b.cpus {
		return BusyReading{}, fmt.Errorf("the CPUs online went from %d to %d in the window", a.cpus, b.cpus)
	}
	if b.idle < a.idle || b.kernel < a.kernel || b.user < a.user {
		return BusyReading{}, fmt.Errorf("a counter went back in the window, from %+v to %+v", a, b)
	}
	idle, total := b.idle-a.idle, (b.kernel-a.kernel)+(b.user-a.user)
	if total == 0 {
		return BusyReading{}, fmt.Errorf("the counters did not move in the window, from %+v", a)
	}
	if idle > total {
		return BusyReading{}, fmt.Errorf("the counters give more idle time than time, %d of %d, so a figure below 0", idle, total)
	}
	return BusyReading{Busy: float64(total-idle) / float64(total) * float64(b.cpus), CPUs: b.cpus}, nil
}
