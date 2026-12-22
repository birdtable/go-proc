package load

import (
	"strings"
	"testing"
)

// TestBusyIsTheShareOfTheTimeThatWasNotIdleTimesTheCPUs: of two planted samples of 4 CPUs, whose
// kernel time holds the idle time as Windows' does, the figure is the time not idle over the time
// that passed, times 4: 0 when all of it was idle, 4 when none was, and 1 when three quarters were.
//
// What it costs when this fails: a caller reads an idle machine as busy, or a busy one as idle.
func TestBusyIsTheShareOfTheTimeThatWasNotIdleTimesTheCPUs(t *testing.T) {
	t.Parallel()
	from := cpuTimes{idle: 1000, kernel: 2000, user: 3000, cpus: 4}
	for _, c := range []struct {
		name               string
		idle, kernel, user uint64
		want               float64
	}{
		{"all idle", 400, 400, 0, 0},
		{"none idle", 0, 100, 300, 4},
		{"three quarters idle", 300, 350, 50, 1},
	} {
		to := cpuTimes{idle: from.idle + c.idle, kernel: from.kernel + c.kernel, user: from.user + c.user, cpus: 4}
		if r, err := moved(from, to); err != nil || r != (BusyReading{Busy: c.want, CPUs: 4}) {
			t.Errorf("%s: %+v, %v; want Busy %v of 4 CPUs", c.name, r, err, c.want)
		}
	}
}

// TestBusyRefusesCountersThatGiveNoFigure: two planted samples whose counters went back, one row a
// counter, did not move, or hold more idle time than time, a figure below 0, or whose count of CPUs
// changed, give the zero BusyReading and an error that says which. The row whose idle time alone went
// back is the figure above the CPU count, which no other samples make.
//
// What it costs when this fails: a caller takes a figure made up from broken counters for the
// machine's, and starts work on a machine that is full, or holds it on an idle one.
func TestBusyRefusesCountersThatGiveNoFigure(t *testing.T) {
	t.Parallel()
	from := cpuTimes{idle: 1000, kernel: 2000, user: 3000, cpus: 4}
	for _, c := range []struct {
		name string
		to   cpuTimes
		says string
	}{
		{"idle back, a figure above the CPUs", cpuTimes{idle: 900, kernel: 2200, user: 3200, cpus: 4}, "went back"},
		{"kernel back", cpuTimes{idle: 1000, kernel: 1900, user: 3400, cpus: 4}, "went back"},
		{"user back", cpuTimes{idle: 1100, kernel: 2400, user: 2900, cpus: 4}, "went back"},
		{"still", from, "did not move"},
		{"more idle than time, a figure below 0", cpuTimes{idle: 1401, kernel: 2300, user: 3100, cpus: 4}, "below 0"},
		{"a CPU more", cpuTimes{idle: 1100, kernel: 2200, user: 3200, cpus: 5}, "from 4 to 5"},
		{"a CPU fewer", cpuTimes{idle: 1100, kernel: 2200, user: 3200, cpus: 3}, "from 4 to 3"},
	} {
		if r, err := moved(from, c.to); err == nil || !strings.Contains(err.Error(), c.says) || r != (BusyReading{}) {
			t.Errorf("%s: %+v, %v; want the zero BusyReading and an error that says %q", c.name, r, err, c.says)
		}
	}
}
