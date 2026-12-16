package proc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the system's process information is ntdll's NtQuerySystemInformation, in x/sys alone
)

// switchesHere is whether SwitchesOf reads this system.
const switchesHere = true

// threadInformation is ntdll's SYSTEM_THREAD_INFORMATION, the entry that follows a process's
// SYSTEM_PROCESS_INFORMATION once for each of its threads, which x/sys does not declare: its
// sizes and offsets are what SwitchesOf reads.
type threadInformation struct {
	KernelTime, UserTime, CreateTime int64
	WaitTime                         uint32
	StartAddress                     uintptr
	ClientID                         [2]uintptr
	Priority, BasePriority           int32
	ContextSwitches                  uint32
	ThreadState, WaitReason          uint32
}

// The layout switchesIn reads: the sizes of an entry and a thread's, and the offsets in them of the
// fields it reads, as this architecture's alignment gives them.
const (
	processEntrySize = int(unsafe.Sizeof(windows.SYSTEM_PROCESS_INFORMATION{}))
	threadsOffset    = int(unsafe.Offsetof(windows.SYSTEM_PROCESS_INFORMATION{}.NumberOfThreads))
	pidOffset        = int(unsafe.Offsetof(windows.SYSTEM_PROCESS_INFORMATION{}.UniqueProcessID))
	threadEntrySize  = int(unsafe.Sizeof(threadInformation{}))
	switchesOffset   = int(unsafe.Offsetof(threadInformation{}.ContextSwitches))
)

// processInformationBuffer is the first buffer's size for the system's process information, and
// processInformationMax the most it grows to: an entry is 256 bytes on a 64-bit system and each of
// its threads 80, so a system of 1,000 processes of 20 threads each fills under 2 MiB.
const processInformationBuffer, processInformationMax = 1 << 18, 1 << 26

// switchesOf is pid's switches: Total alone, the sum of each of its threads' ContextSwitches in one
// read of the system's process information.
func switchesOf(pid int) (Switches, error) {
	buf, err := processInformation()
	if err != nil {
		return Switches{}, err
	}
	total, found, err := switchesIn(buf, uint64(pid)) //nolint:gosec // G115: SwitchesOf took a pid of 1 or more
	switch {
	case err != nil:
		return Switches{}, err
	case !found:
		return Switches{}, errNoProcess
	}
	return Switches{Total: total, TotalRead: true}, nil
}

// processInformation is NtQuerySystemInformation's SystemProcessInformation, into a buffer that
// grows until the list fits, up to processInformationMax.
func processInformation() ([]byte, error) {
	buf := make([]byte, processInformationBuffer)
	for {
		var n uint32
		err := windows.NtQuerySystemInformation(windows.SystemProcessInformation, unsafe.Pointer(&buf[0]), uint32(len(buf)), &n) //nolint:gosec // G103, G115: the call fills the buffer by its address and its size, at most processInformationMax
		if errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) && len(buf) < processInformationMax {
			buf = make([]byte, min(max(int(n)+int(n)/8, 2*len(buf)), processInformationMax))
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("proc: NtQuerySystemInformation(SystemProcessInformation): %w", err)
		}
		if int(n) > len(buf) {
			return nil, fmt.Errorf("proc: NtQuerySystemInformation(SystemProcessInformation) gives %d bytes in a buffer of %d", n, len(buf))
		}
		return buf[:n], nil
	}
}

// switchesIn is the sum of the ContextSwitches of each thread of process pid's entry in buf, the
// system's process information, and whether buf holds an entry of pid. An entry or a thread that
// would end past buf, or a next entry that does not move forward, is an error.
func switchesIn(buf []byte, pid uint64) (total uint64, found bool, err error) {
	word := func(at int) uint64 {
		if unsafe.Sizeof(uintptr(0)) == 8 {
			return binary.LittleEndian.Uint64(buf[at:])
		}
		return uint64(binary.LittleEndian.Uint32(buf[at:]))
	}
	for at := 0; ; {
		if at+processEntrySize > len(buf) {
			return 0, false, fmt.Errorf("proc: the system's process information has an entry at byte %d that ends past its %d bytes", at, len(buf))
		}
		if word(at+pidOffset) == pid {
			threads := int(binary.LittleEndian.Uint32(buf[at+threadsOffset:]))
			if threads > (len(buf)-at-processEntrySize)/threadEntrySize {
				return 0, false, fmt.Errorf("proc: the system's process information gives process %d %d threads, past its %d bytes", pid, threads, len(buf))
			}
			for i := range threads {
				total += uint64(binary.LittleEndian.Uint32(buf[at+processEntrySize+i*threadEntrySize+switchesOffset:]))
			}
			return total, true, nil
		}
		next := int(binary.LittleEndian.Uint32(buf[at:]))
		if next == 0 {
			return 0, false, nil
		}
		if next < processEntrySize {
			return 0, false, fmt.Errorf("proc: the system's process information has an entry at byte %d whose next is %d bytes on, inside it", at, next)
		}
		at += next
	}
}
