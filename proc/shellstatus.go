package proc

import "os"

// ShellStatus is the status a shell reports for the run, for a caller that exits with its
// program's status: Code for EndExited; for EndSignal, 128 and the signal's number, what a POSIX
// shell reports, 143 for SIGTERM and 137 for SIGKILL; for EndAbnormal, Status, the NTSTATUS. On
// Windows each is the 32-bit exit code as an int32, as cmd.exe gives it in ERRORLEVEL:
// 0xC000013A is -1073741510. For EndNone, a run refused, ended by go-proc or whose wait failed,
// whose error says which, it is -1, the status no shell gives.
func (r Result) ShellStatus() int { return shellStatus(r.End, r.Code, r.Signal, r.Status) }

// ShellStatus is the status a shell reports for the run, as Result's ShellStatus says.
func (r ForeResult) ShellStatus() int { return shellStatus(r.End, r.Code, r.Signal, r.Status) }

// shellStatus is ShellStatus of a run that ended as end says, with code, sig and status.
func shellStatus(end EndKind, code int, sig os.Signal, status uint32) int {
	switch end {
	case EndExited:
		return int(int32(code)) //nolint:gosec // G115: a Windows exit code is 32 bits, read as cmd.exe reads it; a Unix one is 0 to 255
	case EndSignal:
		return shellSignal(sig)
	case EndAbnormal:
		return int(int32(status)) //nolint:gosec // G115: an NTSTATUS is 32 bits, read as cmd.exe reads it
	case EndNone:
	}
	return -1
}
