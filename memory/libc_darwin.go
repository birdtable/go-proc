//go:build darwin

package memory

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall" //nolint:depguard // arch.ports.23: syscall6, linked by name to call libSystem's host_statistics64 and host_page_size with no cgo, as proc/libc_darwin.go does
	"unsafe"
)

// memory calls libSystem on macOS as proc does (proc/libc_darwin.go), with no cgo: each function is
// imported from libSystem here, a trampoline in libc_darwin_$GOARCH.s jumps to it, and syscall's
// syscall6 is linked by name to call it at its trampoline's address. No sysctl gives the wired page
// count on current macOS, so InUse needs the Mach host's statistics. The functions, and no other:
//   - mach_host_self, the host's name port, asked once per process;
//   - host_statistics64, the host's VM statistics by HOST_VM_INFO64;
//   - host_page_size, the kernel's page size, the size of the pages those statistics count.

//go:linkname syscall6 syscall.syscall6
func syscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno) //nolint:revive // argument-limit: syscall's own signature, which the link must match

//go:cgo_import_dynamic libc_mach_host_self mach_host_self "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_host_statistics64 host_statistics64 "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_host_page_size host_page_size "/usr/lib/libSystem.B.dylib"

// The trampolines' addresses, each set by its DATA line in libc_darwin_$GOARCH.s.
var hostSelfAddr, hostStatisticsAddr, hostPageSizeAddr uintptr //nolint:gochecknoglobals // set by the assembly's DATA lines, the libc functions' trampolines

const (
	// <mach/host_info.h>'s HOST_VM_INFO64, the flavor of the VM statistics.
	hostVMInfo64 = 4
	// vmStatistics64Size is the size of <mach/vm_statistics.h>'s struct vm_statistics64 up to its
	// rev1 fields, internal_page_count and compressor_page_count among them, and hostVMInfo64Count
	// that size in integer_t, HOST_VM_INFO64_REV1_COUNT. A later macOS's struct is longer; asked for
	// this count, the kernel fills this much of it.
	vmStatistics64Size = 152
	hostVMInfo64Count  = vmStatistics64Size / 4
)

// hostPort is mach_host_self's port, asked once: each call adds a reference to the port that
// nothing here gives back. 0 is none.
var hostPort = sync.OnceValue(func() uint32 { //nolint:gochecknoglobals // a port asked for once per process
	// mach_host_self takes nothing and gives a mach_port_t, never an errno.
	r, _, _ := syscall6(hostSelfAddr, 0, 0, 0, 0, 0, 0) //nolint:errcheck // see above
	return uint32(r)
})

// vmStats is a struct vm_statistics64's first vmStatistics64Size bytes, as 8-byte words: the struct
// is aligned to 8 bytes.
type vmStats [vmStatistics64Size / 8]uint64

// vmStatistics is the host's struct vm_statistics64, its first vmStatistics64Size bytes, by
// host_statistics64.
func vmStatistics() ([]byte, error) {
	return hostStatistics(hostPort(), hostStatistics64)
}

// hostStatistics is the struct call fills for port, as host_statistics64 does, its bytes as
// decodeInUse reads them. No port is refused before call is made; a kern_return_t other than
// KERN_SUCCESS, and a count other than the one asked for, are refused.
func hostStatistics(port uint32, call func(port uint32, stats *vmStats, count *uint32) int32) ([]byte, error) {
	if port == 0 {
		return nil, errors.New("mach_host_self gives no port")
	}
	var stats vmStats
	count := uint32(hostVMInfo64Count)
	if kr := call(port, &stats, &count); kr != 0 {
		return nil, fmt.Errorf("host_statistics64(HOST_VM_INFO64) gives kern_return_t %d", kr)
	}
	if count != hostVMInfo64Count {
		return nil, fmt.Errorf("host_statistics64(HOST_VM_INFO64) gives %d integers, not the %d asked for", count, hostVMInfo64Count)
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(&stats)), vmStatistics64Size), nil //nolint:gosec // G103: the struct's bytes, read by decodeInUse at its offsets
}

// hostStatistics64 is libSystem's host_statistics64 of HOST_VM_INFO64 for port, into stats, with
// count the integers asked for and then given.
func hostStatistics64(port uint32, stats *vmStats, count *uint32) int32 {
	// host_statistics64 fills the struct and the count by their addresses (G103), and gives a
	// kern_return_t, never an errno.
	r, _, _ := syscall6(hostStatisticsAddr, uintptr(port), hostVMInfo64, uintptr(unsafe.Pointer(stats)), uintptr(unsafe.Pointer(count)), 0, 0) //nolint:errcheck,gosec // see above
	runtime.KeepAlive(stats)
	runtime.KeepAlive(count)
	return int32(r) //nolint:gosec // G115: the kern_return_t it gives, a C int
}

// kernelPageSize is the kernel's page size, by host_page_size: the size of the pages
// host_statistics64 and the vm.page_*_count sysctls count. Not hw.pagesize, which is the calling
// task's page size: 4096 in a darwin/amd64 build that Rosetta translates on Apple silicon, whose
// kernel's pages are 16384 bytes. No port, a kern_return_t other than KERN_SUCCESS, and a size of 0
// are refused.
func kernelPageSize() (uint64, error) {
	port := hostPort()
	if port == 0 {
		return 0, errors.New("mach_host_self gives no port")
	}
	var size uintptr
	if kr := hostPageSize(port, &size); kr != 0 {
		return 0, fmt.Errorf("host_page_size gives kern_return_t %d", kr)
	}
	if size == 0 {
		return 0, errors.New("host_page_size gives 0")
	}
	return uint64(size), nil
}

// hostPageSize calls host_page_size, which fills size, a vm_size_t, by its address (G103), and
// gives a kern_return_t, never an errno.
func hostPageSize(port uint32, size *uintptr) int32 {
	r, _, _ := syscall6(hostPageSizeAddr, uintptr(port), uintptr(unsafe.Pointer(size)), 0, 0, 0, 0) //nolint:errcheck,gosec // see above
	runtime.KeepAlive(size)
	return int32(r) //nolint:gosec // G115: the kern_return_t it gives, a C int
}
