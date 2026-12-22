//go:build live

package load

import (
	"context"
	"sync"
	"testing"
	"time"
)

// The live rows read this machine's own counters, so a step of CI's live job runs them alone, with no
// other package's tests beside them, and one after the other.

// TestBusyLiveRisesUnderASpinnerACPU: the least busy of five windows is at least half the machine's
// CPUs higher while a goroutine a CPU spins than the least busy window before. A hosted runner is
// still busy with the build at first, so the windows before go on until one is under a quarter of the
// CPUs, or 50 are read. The spinners are this test's own goroutines, and end with it, or at their
// ctx's 30 seconds.
//
// What it costs when this fails: Busy gives a figure that a full machine does not raise, and a caller
// goes on starting work on it.
func TestBusyLiveRisesUnderASpinnerACPU(t *testing.T) { //nolint:paralleltest // serial: it reads the whole machine's load, which a parallel row adds to
	quiet := leastBusy(t, 50, 0.25)
	ctx, stop := context.WithTimeout(t.Context(), 30*time.Second)
	var spinners sync.WaitGroup
	defer spinners.Wait()
	defer stop()
	for range quiet.CPUs {
		spinners.Go(func() {
			for ctx.Err() == nil { // the spin is the load
			}
		})
	}
	full := leastBusy(t, 5, 0)
	t.Logf("of %d CPUs, %.2f busy before and %.2f under a spinner each", quiet.CPUs, quiet.Busy, full.Busy)
	if full.Busy < quiet.Busy+float64(quiet.CPUs)/2 {
		t.Errorf("%.2f CPUs busy under a spinner on each of %d, and %.2f before; want at least half the CPUs more", full.Busy, quiet.CPUs, quiet.Busy)
	}
}

// leastBusy is the least busy of windows of 200 milliseconds: as many as most says, or fewer when one
// is under the share low of the CPUs.
func leastBusy(t *testing.T, most int, low float64) BusyReading {
	t.Helper()
	var least BusyReading
	for i := range most {
		r, err := Busy(t.Context(), 200*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 || r.Busy < least.Busy {
			least = r
		}
		if r.Busy < low*float64(r.CPUs) {
			break
		}
	}
	return least
}

// TestBusyLiveCountersCoverEveryCPU: over two seconds the kernel and user times together move by the
// time that passed on each of the CPUs the sample counts, to within a quarter, and that count is
// Online's.
//
// What it costs when this fails: the times are of fewer processors than CPUs says, and a caller takes
// part of the machine for the whole.
func TestBusyLiveCountersCoverEveryCPU(t *testing.T) { //nolint:paralleltest // serial: the other row spins every CPU, which would hold this one's clock back
	a, err := sample()
	if err != nil {
		t.Fatal(err)
	}
	from := time.Now()
	time.Sleep(2 * time.Second) //nolint:forbidigo // tests.isolation.6: the counters move with the machine's clock, so the row lets real time pass
	b, err := sample()
	if err != nil {
		t.Fatal(err)
	}
	passed := time.Since(from)
	covered := float64((b.kernel-a.kernel)+(b.user-a.user)) * 100 / float64(passed.Nanoseconds())
	t.Logf("the times cover %.3f CPUs, and the sample counts %d", covered, b.cpus)
	if share := covered / float64(b.cpus); share < 0.75 || share > 1.25 {
		t.Errorf("the times moved by %.3f CPUs' worth of the time that passed; want the sample's %d, to within a quarter", covered, b.cpus)
	}
	if n, err := Online(); err != nil || b.cpus != n {
		t.Errorf("the sample counts %d CPUs; Online() = %d, %v", b.cpus, n, err)
	}
}
