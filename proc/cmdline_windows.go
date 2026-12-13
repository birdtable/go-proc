package proc

import (
	"context"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a process's command line is read by NtQueryInformationProcess, in x/sys alone
)

// cmdlines is Cmdlines: the processes eachProcess walks, each read by argvOf through cmdlineReads
// until ctx ends. pid 0, the idle process, is no process here. A read opens, reads through and closes
// its own handle of the process (onLive), so a read the listing left past its end holds what it
// reads through by itself.
func cmdlines(ctx context.Context) ([]Cmdline, error) {
	var pids []int
	err := eachProcess(func(e *windows.ProcessEntry32) {
		if e.ProcessID == 0 {
			return
		}
		pids = append(pids, int(e.ProcessID))
	})
	if err != nil {
		return nil, fmt.Errorf("proc: reading the Toolhelp snapshot: %w", err)
	}
	return listCmdlines(ctx, cmdlineReads, pids, func(pid int) func() ([]string, bool) {
		return func() ([]string, bool) {
			return argvOf(uint32(pid)) //nolint:gosec // G115: a pid the snapshot gave as a DWORD
		}
	})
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
	u, ok := unicodeIn(buf, n)
	if !ok {
		return "", false
	}
	return u.String(), true
}

// unicodeIn is the UNICODE_STRING at the start of buf, of which Windows said it wrote n bytes, and
// whether it lies within them, as String needs it to: Length at most MaximumLength, both even, its
// text at the address just after it, and MaximumLength bytes of text within the n written, which
// are within buf. Anything else is no command line, not a read past the block or a panic.
func unicodeIn(buf []uintptr, n uint32) (*windows.NTUnicodeString, bool) {
	head := unsafe.Sizeof(windows.NTUnicodeString{})
	if len(buf) == 0 || uintptr(n) < head || uintptr(n) > uintptr(len(buf))*unsafe.Sizeof(uintptr(0)) {
		return nil, false
	}
	u := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0])) //nolint:gosec // G103: buf begins with the UNICODE_STRING Windows wrote, and is checked to hold it whole
	switch {
	case u.Length > u.MaximumLength, u.Length%2 != 0, u.MaximumLength%2 != 0:
		return nil, false
	case uintptr(unsafe.Pointer(u.Buffer)) != uintptr(unsafe.Pointer(&buf[0]))+head: //nolint:gosec // G103: addresses compared, never made into a pointer
		return nil, false
	case head+uintptr(u.MaximumLength) > uintptr(n):
		return nil, false
	}
	return u, true
}
