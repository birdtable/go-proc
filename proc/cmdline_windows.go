package proc

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a process's command line is read by NtQueryInformationProcess, in x/sys alone
)

// cmdlines is Cmdlines: the processes eachProcess walks, each read by argvOf. pid 0, the idle
// process, is no process here.
func cmdlines() ([]Cmdline, error) {
	var list []Cmdline
	err := eachProcess(func(e *windows.ProcessEntry32) {
		if e.ProcessID == 0 {
			return
		}
		if argv, ok := argvOf(e.ProcessID); ok {
			list = append(list, Cmdline{Pid: int(e.ProcessID), Argv: argv})
		}
	})
	if err != nil {
		return nil, fmt.Errorf("proc: reading the Toolhelp snapshot: %w", err)
	}
	return list, nil
}

// argvOf is pid's arguments, its command line split by DecomposeCommandLine, and whether they were
// read: none where the process would not open for limited query (onLive), has exited, refuses the
// query, or holds an empty command line.
func argvOf(pid uint32) ([]string, bool) {
	var argv []string
	state := onLive(pid, func(h windows.Handle) figureState {
		line, ok := lineOf(h)
		if !ok {
			return figureUnread
		}
		a, err := windows.DecomposeCommandLine(line)
		if err != nil || len(a) == 0 {
			return figureUnread
		}
		argv = a
		return figureRead
	})
	return argv, state == figureRead
}

// lineOf is the command line of the process h opens, by NtQueryInformationProcess's
// ProcessCommandLineInformation, and whether Windows gave it: first the size it needs, then the
// UNICODE_STRING and its text, in a buffer of pointers so the string's own pointer is aligned.
func lineOf(h windows.Handle) (string, bool) {
	var n uint32
	_ = windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, nil, 0, &n) //nolint:errcheck // the first call gives the size alone, with STATUS_INFO_LENGTH_MISMATCH
	const word = uint32(unsafe.Sizeof(uintptr(0)))
	if n < uint32(unsafe.Sizeof(windows.NTUnicodeString{})) {
		return "", false
	}
	size := (n + word - 1) / word * word
	buf := make([]uintptr, size/word)
	if windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), size, &n) != nil { //nolint:gosec // G103: Windows writes at most size bytes into the buffer, whose address and size it is given
		return "", false
	}
	return (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0])).String(), true //nolint:gosec // G103: the buffer begins with the UNICODE_STRING Windows wrote, whose text follows it in the same buffer
}
