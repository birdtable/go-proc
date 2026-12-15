package proc

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the test reads its own thread's CPU time by GetThreadTimes, which x/sys does not wrap, from kernel32
)

// threadCPU is the kernel and user time of the calling thread, by GetThreadTimes of its
// pseudo-handle.
func threadCPU() (time.Duration, error) {
	var created, exited, kernel, user windows.Filetime
	r, _, err := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetThreadTimes").Call(
		uintptr(windows.CurrentThread()),
		uintptr(unsafe.Pointer(&created)), //nolint:gosec // G103: the call fills the FILETIME Windows defines, by its address
		uintptr(unsafe.Pointer(&exited)),  //nolint:gosec // G103: as above
		uintptr(unsafe.Pointer(&kernel)),  //nolint:gosec // G103: as above
		uintptr(unsafe.Pointer(&user)),    //nolint:gosec // G103: as above
	)
	if r == 0 {
		return 0, fmt.Errorf("GetThreadTimes of this thread: %w", err)
	}
	return time.Duration(filetimeCount(kernel)+filetimeCount(user)) * 100, nil
}

// spinSlack is what OwnCPU may rise by past what the helper's one spinning thread counted: the
// scheduler's tick, at which Windows charges both figures, and what the helper's other threads,
// the runtime's own, spend meanwhile.
const spinSlack = 100 * time.Millisecond

// TestOwnCPURisesByNoMoreThanAHelperSpinsOnOneThread: a helper, with its goroutine locked to its
// thread, reads OwnCPU, spins that thread until its own CPU clock has counted spinFor, and reads
// OwnCPU again. Neither read is an error, and the second is no less than the first and at most it
// plus what the thread's clock counted and spinSlack: the helper does nothing else, so the spin is
// nearly all of its figure's rise. It runs in a helper, as there no other test runs beside it to add
// to the figure. The thread's clock converts GetThreadTimes' 100 ns units by its own product, so a
// wrong unit in OwnCPU's read of GetProcessTimes gives a rise many times the spin.
//
// What it costs when this fails: a caller that bills or bounds its own work by OwnCPU reads more
// than it spent, as a figure in the wrong unit, and its own work reads as many times what it did.
func TestOwnCPURisesByNoMoreThanAHelperSpinsOnOneThread(t *testing.T) {
	t.Parallel()
	res, err := Run(t.Context(), helperCmd(t, "own-spin"))
	got := map[string]int64{}
	for line := range strings.Lines(string(res.Stdout)) {
		f := strings.Fields(line)
		if len(f) == 2 {
			if n, err := strconv.ParseInt(f[1], 10, 64); err == nil {
				got[f[0]] = n
			}
		}
	}
	before, after, spent := got["before"], got["after"], got["spent"]
	if err != nil || len(got) != 3 || after < before || spent < int64(spinFor) || after-before > spent+int64(spinSlack) {
		t.Errorf("a helper that read OwnCPU around a spin of one thread: %v, stdout %q, stderr %q, want before, after and spent, spent at least %v, and after no less than before and at most it plus spent and %v", err, res.Stdout, res.Stderr, spinFor, spinSlack)
	}
}
