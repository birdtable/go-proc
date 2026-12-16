package memory

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"time"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the machine's memory is read by kernel32's and ntdll's calls, in x/sys alone
)

// kernel32 is the DLL loaded from the system folder alone, never by the search path; x/sys wraps
// neither GlobalMemoryStatusEx nor GetSystemInfo.
func kernel32() *windows.LazyDLL {
	return windows.NewLazySystemDLL("kernel32.dll")
}

// memoryStatusEx is sysinfoapi.h's MEMORYSTATUSEX, its fields read here by name.
type memoryStatusEx struct {
	length    uint32
	_         uint32 // dwMemoryLoad
	totalPhys uint64
	availPhys uint64
	_         [5]uint64 // ullTotalPageFile, ullAvailPageFile, ullTotalVirtual, ullAvailVirtual, ullAvailExtendedVirtual
}

// systemInfo is sysinfoapi.h's SYSTEM_INFO, its page size read here by name.
type systemInfo struct {
	_        uint32 // wProcessorArchitecture and wReserved
	pageSize uint32
	_        [3]uintptr // lpMinimumApplicationAddress, lpMaximumApplicationAddress, dwActiveProcessorMask
	_        [3]uint32  // dwNumberOfProcessors, dwProcessorType, dwAllocationGranularity
	_        [2]uint16  // wProcessorLevel, wProcessorRevision
}

// errNoPressure is Pressure's Unread line on Windows.
var errNoPressure = errors.New("the system keeps no pressure level or stall figure; MEMORYSTATUSEX's dwMemoryLoad is the share of memory in use, not a pressure")

// read reads GlobalMemoryStatusEx for Total, Available and InUse, the page files' pages in use by
// NtQuerySystemInformation for SwapUsed, and the tick count for Boot; Reclaimable is left unread,
// with errNoReclaimable's line. A GlobalMemoryStatusEx that
// fails, or gives a Total of 0, is an error.
func read() (Reading, error) {
	s := memoryStatusEx{length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if r, _, err := kernel32().NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&s))); r == 0 { //nolint:gosec // G103: the call fills the struct Windows defines, by its address
		return Reading{}, fmt.Errorf("GlobalMemoryStatusEx: %w", err)
	}
	r, err := fromStatus(s)
	if err != nil {
		return Reading{}, err
	}
	r.unread("Reclaimable", errNoReclaimable)
	if v, err := swapUsed(); err != nil {
		r.unread("SwapUsed", err)
	} else {
		r.SwapUsed = &v
	}
	r.unread("Pressure", errNoPressure)
	if t, err := bootAt(time.Now(), windows.DurationSinceBoot()); err != nil {
		r.unread("Boot", err)
	} else {
		r.Boot = t
	}
	return r, nil
}

// fromStatus is the Reading's Total, Available and InUse from s. A Total of 0 is an error; an
// Available above the Total is left unread, and InUse with it.
func fromStatus(s memoryStatusEx) (Reading, error) {
	if s.totalPhys == 0 {
		return Reading{}, errors.New("GlobalMemoryStatusEx gives a ullTotalPhys of 0")
	}
	r := Reading{Total: s.totalPhys}
	if s.availPhys > s.totalPhys {
		r.unread("Available", fmt.Errorf("GlobalMemoryStatusEx gives a ullAvailPhys of %d above its ullTotalPhys of %d", s.availPhys, s.totalPhys))
	} else {
		v := s.availPhys
		r.Available = &v
	}
	r.inUseFromAvailable()
	return r, nil
}

// bootAt is now less since, the time since boot by the tick count, with no monotonic reading. A
// since not above zero is refused.
func bootAt(now time.Time, since time.Duration) (time.Time, error) {
	if since <= 0 {
		return time.Time{}, fmt.Errorf("GetTickCount64 gives %v since boot", since)
	}
	return now.Round(0).Add(-since), nil
}

// pageFileBuffer is the first buffer's size for the page files' list, and pageFileBufferMax the
// most it grows to: an entry is 32 bytes on a 64-bit system, and its file's name.
const pageFileBuffer, pageFileBufferMax = 1 << 10, 1 << 20

// swapUsed is the pages in use of every page file, by NtQuerySystemInformation's
// SystemPageFileInformation, times the page size GetSystemInfo gives.
func swapUsed() (uint64, error) {
	var si systemInfo
	kernel32().NewProc("GetSystemInfo").Call(uintptr(unsafe.Pointer(&si))) //nolint:errcheck,gosec // G103: the call fills the struct Windows defines, by its address, and returns nothing
	buf := make([]byte, pageFileBuffer)
	for {
		var n uint32
		err := windows.NtQuerySystemInformation(windows.SystemPageFileInformation, unsafe.Pointer(&buf[0]), uint32(len(buf)), &n) //nolint:gosec // G103, G115: the call fills the buffer by its address and its size, at most pageFileBufferMax
		if errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) && len(buf) < pageFileBufferMax {
			buf = make([]byte, min(max(int(n), 2*len(buf)), pageFileBufferMax))
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("NtQuerySystemInformation(SystemPageFileInformation): %w", err)
		}
		if int(n) > len(buf) {
			return 0, fmt.Errorf("NtQuerySystemInformation(SystemPageFileInformation) gives %d bytes in a buffer of %d", n, len(buf))
		}
		pages, err := decodePageFiles(buf[:n])
		if err != nil {
			return 0, err
		}
		return swapBytes(pages, uint64(si.pageSize))
	}
}

// pageFileEntry is the size of the fixed part of an SYSTEM_PAGEFILE_INFORMATION entry: the ULONG
// NextEntryOffset, TotalSize, TotalInUse and PeakUsage, and the UNICODE_STRING PageFileName.
const pageFileEntry = 16 + unsafe.Sizeof(windows.NTUnicodeString{})

// decodePageFiles is the sum of TotalInUse over the SYSTEM_PAGEFILE_INFORMATION entries in b, each
// at its NextEntryOffset from the one before; no entry at all is no page file, and 0 pages. An entry
// cut short, an offset that does not reach past its entry's fixed part, and an in use above its
// TotalSize are refused.
func decodePageFiles(b []byte) (uint64, error) {
	var pages uint64
	for off := 0; off < len(b); {
		if uintptr(len(b)-off) < pageFileEntry {
			return 0, fmt.Errorf("SystemPageFileInformation gives an entry of %d bytes at %d, not the %d of its fixed part", len(b)-off, off, pageFileEntry)
		}
		next := binary.NativeEndian.Uint32(b[off:])
		total, inUse := binary.NativeEndian.Uint32(b[off+4:]), binary.NativeEndian.Uint32(b[off+8:])
		if inUse > total {
			return 0, fmt.Errorf("SystemPageFileInformation gives a page file of %d pages with %d in use", total, inUse)
		}
		pages += uint64(inUse)
		if next == 0 {
			return pages, nil
		}
		if uintptr(next) < pageFileEntry || uint64(next) >= uint64(len(b)-off) {
			return 0, fmt.Errorf("SystemPageFileInformation gives a next entry at %d from %d, in %d bytes", next, off, len(b))
		}
		off += int(next)
	}
	return pages, nil
}

// swapBytes is pages of size bytes. A size of 0, and a product past 64 bits, are refused.
func swapBytes(pages, size uint64) (uint64, error) {
	if size == 0 {
		return 0, errors.New("GetSystemInfo gives a dwPageSize of 0")
	}
	hi, b := bits.Mul64(pages, size)
	if hi != 0 {
		return 0, fmt.Errorf("%d pages of %d bytes overflow", pages, size)
	}
	return b, nil
}
