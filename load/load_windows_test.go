package load

import (
	"errors"
	"runtime"
	"testing"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the test bounds the count by GetMaximumProcessorCount, in x/sys alone
)

// TestReadRefusesWithErrNoAverageOnWindows: on Windows Read returns a zero Reading and an error
// that matches ErrNoAverage and errors.ErrUnsupported, though Online counts the CPUs there.
//
// What it costs when this fails: a caller on Windows reads a load of zero, or one made up, and
// takes the machine for idle when no figure was read at all.
func TestReadRefusesWithErrNoAverageOnWindows(t *testing.T) {
	t.Parallel()
	r, err := Read()
	if !errors.Is(err, ErrNoAverage) || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("Read() error = %v; want one that matches ErrNoAverage and errors.ErrUnsupported", err)
	}
	if r != (Reading{}) {
		t.Fatalf("Read() = %+v with its error; want the zero Reading", r)
	}
}

// TestOnlineIsTheActiveProcessorsOfEveryGroup: on Windows Online gives at least runtime.NumCPU(),
// the processors this process may use, and at most GetMaximumProcessorCount over every group,
// the processors the machine can have.
//
// What it costs when this fails: a caller divides by another count than the machine's processors
// active, or by one group's, and holds its work at the wrong load.
func TestOnlineIsTheActiveProcessorsOfEveryGroup(t *testing.T) {
	t.Parallel()
	n, err := Online()
	if err != nil {
		t.Fatal(err)
	}
	most := int(windows.GetMaximumProcessorCount(windows.ALL_PROCESSOR_GROUPS))
	if n < runtime.NumCPU() || n > most {
		t.Fatalf("Online() = %d; want from runtime.NumCPU()'s %d to GetMaximumProcessorCount's %d", n, runtime.NumCPU(), most)
	}
}
