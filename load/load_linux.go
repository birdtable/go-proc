package load

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	pscommon "github.com/shirou/gopsutil/v4/common"
	psload "github.com/shirou/gopsutil/v4/load"
)

// procDir is the folder gopsutil reads loadavg from. It is pinned by gopsutil's context key, which
// it asks before the HOST_PROC variable, so no variable of the caller's environment moves the
// read to another file.
const procDir = "/proc"

// pinned is ctx with gopsutil's HOST_PROC set to procDir.
func pinned(ctx context.Context) context.Context {
	return context.WithValue(ctx, pscommon.EnvKey, pscommon.EnvMap{pscommon.HostProcEnvKey: procDir})
}

// read reads the averages by gopsutil's load.Avg: /proc/loadavg, and sysinfo(2) when that file
// cannot be read or a field of it parsed. A file of fewer than three fields is an error. It starts
// no program.
func read() ([3]float64, error) {
	return avg(pinned(context.Background())) //nolint:forbidigo // go.concurrency.1: Read takes no context; this one carries the HOST_PROC pin alone, and nothing Avg does on Linux, a file read or sysinfo(2), waits on one
}

// avg is gopsutil's reading under ctx. A panic in it is an error: gopsutil v4.26.10 indexes the
// first three fields of loadavg without counting them, so a file of fewer, such as an empty one a
// container masks /proc/loadavg with, panics in place of failing.
func avg(ctx context.Context) (out [3]float64, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = [3]float64{}, fmt.Errorf("gopsutil's load.Avg failed on the source: %v", r)
		}
	}()
	a, err := psload.AvgWithContext(ctx)
	if err != nil {
		return [3]float64{}, err
	}
	return [3]float64{a.Load1, a.Load5, a.Load15}, nil
}

// onlineFile is the kernel's list of the CPUs online. Its path is fixed: no variable moves it.
const onlineFile = "/sys/devices/system/cpu/online"

// online counts the CPUs onlineFile names.
func online() (int, error) {
	b, err := os.ReadFile(onlineFile)
	if err != nil {
		return 0, err
	}
	return countCPUs(string(b))
}

// maxCPUs is above any CPU count Linux builds for (its NR_CPUS goes to 8192), so a list that names
// more is refused before a sum can overflow.
const maxCPUs = 1 << 16

// countCPUs counts the CPUs of a kernel CPU list, "0-3,5\n": numbers and ranges split by commas,
// with a newline at its end. An empty list, a part that is not a number or a range, a range that
// runs backwards, or a count above maxCPUs is an error.
func countCPUs(list string) (int, error) {
	s := strings.TrimSuffix(list, "\n")
	if s == "" {
		return 0, fmt.Errorf("%s is empty", onlineFile)
	}
	n := 0
	for part := range strings.SplitSeq(s, ",") {
		lo, hi, isRange := strings.Cut(part, "-")
		if !isRange {
			hi = lo
		}
		a, errA := strconv.ParseUint(lo, 10, 16)
		b, errB := strconv.ParseUint(hi, 10, 16)
		if errA != nil || errB != nil || b < a {
			return 0, fmt.Errorf("%s holds %q, not a CPU or a range of CPUs", onlineFile, part)
		}
		if n += int(b-a) + 1; n > maxCPUs {
			return 0, fmt.Errorf("%s names more than %d CPUs", onlineFile, maxCPUs)
		}
	}
	return n, nil
}
