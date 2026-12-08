//go:build windows

package proc

import (
	"fmt"
	"testing"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a process is ended by TerminateProcess on a handle, which the calls of x/sys alone open
)

// TestOnWindowsShellStatusIsTheCodeTerminateProcessGaveAsCmdReportsIt: a helper that writes its pid
// and holds, ended by the test's TerminateProcess with code 7, reads ShellStatus 7 (EndExited); with
// 0xBFFFFFFF, the largest code below the NTSTATUS error values, -1073741825 (EndExited); and
// with 0xC000013A, STATUS_CONTROL_C_EXIT, reads -1073741510 (EndAbnormal), the code as an int32, as
// cmd.exe gives it in ERRORLEVEL.
//
// What it costs when this fails: a caller that exits with its program's status gives another number
// than cmd.exe would, as the large positive Code of an NTSTATUS read as a uint32.
func TestOnWindowsShellStatusIsTheCodeTerminateProcessGaveAsCmdReportsIt(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		code uint32
		end  EndKind
		want int
	}{{7, EndExited, 7}, {0xBFFFFFFF, EndExited, -1073741825}, {0xC000013A, EndAbnormal, -1073741510}} {
		res, err, ended := onPid(t, helperCmd(t, "pid-hold"), func(pid int) error {
			h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
			if err != nil {
				return fmt.Errorf("open %d: %w", pid, err)
			}
			defer windows.CloseHandle(h)
			if err := windows.TerminateProcess(h, c.code); err != nil {
				return fmt.Errorf("terminate %d: %w", pid, err)
			}
			return nil
		})
		if ended != nil || err != nil || res.End != c.end || res.ShellStatus() != c.want {
			t.Errorf("a program ended by TerminateProcess with %#x (%v): %v, End %q, Code %d, ShellStatus %d, want no error, %q and %d", c.code, ended, err, res.End, res.Code, res.ShellStatus(), c.end, c.want)
		}
	}
}
