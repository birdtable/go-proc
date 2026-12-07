package load

import (
	"errors"
	"fmt"
	"math"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the CPUs online are counted by kernel32's GetActiveProcessorCount, in x/sys alone
)

// read refuses: Windows keeps no load average. gopsutil makes one up from a processor queue; this
// package takes none of it.
func read() ([3]float64, error) {
	return [3]float64{}, errors.New("this system keeps no load average")
}

// online is GetActiveProcessorCount over every processor group, the logical processors active now.
// The call gives 0 when it fails, which Online refuses.
func online() (int, error) {
	n := windows.GetActiveProcessorCount(windows.ALL_PROCESSOR_GROUPS)
	if n > math.MaxInt32 {
		return 0, fmt.Errorf("GetActiveProcessorCount(ALL_PROCESSOR_GROUPS) gives %#x", n)
	}
	return int(n), nil
}
