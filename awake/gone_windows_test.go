package awake

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the row keeps its helper's process by a handle, and a failing row names the process a pid opens to, by the calls Windows reads it with
)

// stillActive is GetExitCodeProcess's code for a process that has not exited, STILL_ACTIVE.
const stillActive = 259

// keep holds a handle of pid's process until t ends, opened while it runs: once it exits, Windows
// still opens it by pid and gives that pid to no other process, as when a handle another process
// holds keeps it, as windows-11-arm's runners showed. The row's pid is then one no running
// process has, every run.
func keep(t *testing.T, pid int) {
	t.Helper()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatalf("OpenProcess(%d) of the running helper: %v", pid, err)
	}
	t.Cleanup(func() {
		if err := windows.CloseHandle(h); err != nil {
			t.Errorf("CloseHandle of the helper's process: %v", err)
		}
	})
}

// noProcess is pids no process has while t runs: the id of the thread the test runs on, locked to
// it until t ends, and this process's own pid plus 1, 2 and 3. Windows numbers threads and
// processes from one table, so OpenProcess of the thread's id is ERROR_INVALID_PARAMETER, as of a
// pid nothing has; OpenProcess ignores a pid's low two bits, so it opens this running process by
// each of the other three, which Windows never gives a process, as it gives pids in steps of four.
func noProcess(t *testing.T) []int {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	self := os.Getpid()
	return []int{int(windows.GetCurrentThreadId()), self + 1, self + 2, self + 3}
}

// whose names the process pid opens to, as a failing row reports it: its image, whether it has
// exited and with what code, and when it was made and ended.
func whose(pid int) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return fmt.Sprintf("OpenProcess: %v", err)
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	var image string
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		image = fmt.Sprintf("image ? (%v)", err)
	} else {
		image = windows.UTF16ToString(buf[:n])
	}
	state := "still active"
	var code uint32
	switch err := windows.GetExitCodeProcess(h, &code); {
	case err != nil:
		state = fmt.Sprintf("exit code ? (%v)", err)
	case code != stillActive:
		state = fmt.Sprintf("exited %d", code)
	}
	var made, ended, kernel, user windows.Filetime
	when := ""
	if err := windows.GetProcessTimes(h, &made, &ended, &kernel, &user); err != nil {
		when = fmt.Sprintf(", times ? (%v)", err)
	} else {
		when = ", made " + time.Unix(0, made.Nanoseconds()).UTC().Format(time.RFC3339Nano)
		if code != stillActive {
			when += ", ended " + time.Unix(0, ended.Nanoseconds()).UTC().Format(time.RFC3339Nano)
		}
	}
	return fmt.Sprintf("%s, %s%s", image, state, when)
}
