package memory

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"time"

	"golang.org/x/sys/unix"
)

// read reads the sysctls by the system call, as sysctl(8) does, with no program run. A hw.memsize
// that cannot be read, or is 0, is an error.
func read() (Reading, error) {
	total, err := sysctlUint("hw.memsize")
	if err != nil {
		return Reading{}, err
	}
	if total == 0 {
		return Reading{}, errors.New("sysctl hw.memsize gives 0")
	}
	r := Reading{Total: total}
	r.fromHostStatistics(total)
	if v, err := swapUsed(); err != nil {
		r.unread("SwapUsed", err)
	} else {
		r.SwapUsed = &v
	}
	if v, err := sysctlUint("kern.memorystatus_vm_pressure_level"); err != nil {
		r.unread("Pressure", err)
	} else if v > math.MaxInt32 {
		r.unread("Pressure", fmt.Errorf("sysctl kern.memorystatus_vm_pressure_level gives %#x", v))
	} else {
		r.Pressure = Pressure{Known: true, Level: int(v)}
	}
	if b, err := unix.SysctlRaw("kern.boottime"); err != nil {
		r.unread("Boot", fmt.Errorf("sysctl kern.boottime: %w", err))
	} else if t, err := decodeBoot(b); err != nil {
		r.unread("Boot", err)
	} else {
		r.Boot = t
	}
	return r, nil
}

// unreadSnapshot leaves unread, each with err, the fields one host_statistics64 snapshot gives
// besides InUse: Available, and the page counts it is computed from.
func (r *Reading) unreadSnapshot(err error) {
	for _, f := range []string{"Available", "Free", "Speculative", "Inactive", "Purgeable", "External"} {
		r.unread(f, err)
	}
}

// fromHostStatistics sets Available, InUse and the page counts from one host_statistics64 call and
// the kernel's page size. A page size or a call that fails leaves every one of them unread, each
// with the same line; a figure its decoder refuses leaves InUse unread alone, or Available and the
// page counts together.
func (r *Reading) fromHostStatistics(total uint64) {
	b, size, err := hostPages()
	if err != nil {
		r.unread("InUse", err)
		r.unreadSnapshot(err)
		return
	}
	if v, err := decodeInUse(b, size, total); err != nil {
		r.unread("InUse", err)
	} else {
		r.InUse = &v
	}
	p, err := decodePages(b, size, total)
	if err != nil {
		r.unreadSnapshot(err)
		return
	}
	available := p.free + p.purgeable + p.external
	r.Available, r.Free, r.Speculative, r.Inactive, r.Purgeable, r.External = &available, &p.free, &p.speculative, &p.inactive, &p.purgeable, &p.external
}

// hostPages is the host's struct vm_statistics64, by one host_statistics64 call, and the kernel's
// page size.
func hostPages() ([]byte, uint64, error) {
	size, err := kernelPageSize()
	if err != nil {
		return nil, 0, err
	}
	b, err := vmStatistics()
	if err != nil {
		return nil, 0, err
	}
	return b, size, nil
}

// The offsets in struct vm_statistics64 of the natural_t page counts Read gives or adds up.
const (
	freeOffset        = 0
	inactiveOffset    = 8
	wireOffset        = 12
	purgeableOffset   = 88
	speculativeOffset = 92
	compressorOffset  = 128
	externalOffset    = 136
	internalOffset    = 140
)

// pages are the page counts of one struct vm_statistics64 that Read gives, in bytes.
type pages struct{ free, speculative, inactive, purgeable, external uint64 }

// decodePages reads b, a struct vm_statistics64's first vmStatistics64Size bytes, and gives its
// page counts times size, the page size: free_count less speculative_count, which free_count holds,
// speculative_count, inactive_count, purgeable_count and external_page_count. A struct of another
// length, a page size of 0, speculative pages above free_count, and a free, purgeable and external
// sum, a speculative or an inactive figure above total are refused.
func decodePages(b []byte, size, total uint64) (pages, error) {
	if len(b) != vmStatistics64Size {
		return pages{}, fmt.Errorf("host_statistics64 gives %d bytes, not the %d of struct vm_statistics64", len(b), vmStatistics64Size)
	}
	if size == 0 {
		return pages{}, errors.New("a page size of 0")
	}
	page := func(off int) uint64 { return uint64(binary.NativeEndian.Uint32(b[off:])) }
	freeCount, speculative := page(freeOffset), page(speculativeOffset)
	if speculative > freeCount {
		return pages{}, fmt.Errorf("host_statistics64 gives %d speculative pages above its free_count of %d, which holds them", speculative, freeCount)
	}
	p := pages{freeCount - speculative, speculative, page(inactiveOffset), page(purgeableOffset), page(externalOffset)}
	// Three counts of 32 bits each add up to well under 2^64; each part is then within one of the
	// three figures checked, and so within total.
	for _, c := range [...]struct {
		what string
		n    uint64
	}{{"free, purgeable and external", p.free + p.purgeable + p.external}, {"speculative", p.speculative}, {"inactive", p.inactive}} {
		if hi, v := bits.Mul64(c.n, size); hi != 0 || v > total {
			return pages{}, fmt.Errorf("%d %s pages of %d bytes are above the %d bytes of hw.memsize", c.n, c.what, size, total)
		}
	}
	return pages{p.free * size, p.speculative * size, p.inactive * size, p.purgeable * size, p.external * size}, nil
}

// decodeInUse reads b, a struct vm_statistics64's first vmStatistics64Size bytes, and gives app
// memory, internal_page_count less purgeable_count, and wire_count and compressor_page_count,
// added up and multiplied by size, the page size. A struct of another length, purgeable pages above
// the internal ones, a page size of 0 and a figure above total are refused.
func decodeInUse(b []byte, size, total uint64) (uint64, error) {
	if len(b) != vmStatistics64Size {
		return 0, fmt.Errorf("host_statistics64 gives %d bytes, not the %d of struct vm_statistics64", len(b), vmStatistics64Size)
	}
	if size == 0 {
		return 0, errors.New("a page size of 0")
	}
	page := func(off int) uint64 { return uint64(binary.NativeEndian.Uint32(b[off:])) }
	internal, purgeable := page(internalOffset), page(purgeableOffset)
	if purgeable > internal {
		return 0, fmt.Errorf("host_statistics64 gives %d purgeable pages above its %d internal ones", purgeable, internal)
	}
	// Three counts of 32 bits each add up to well under 2^64.
	pages := internal - purgeable + page(wireOffset) + page(compressorOffset)
	hi, v := bits.Mul64(pages, size)
	if hi != 0 || v > total {
		return 0, fmt.Errorf("%d pages of %d bytes are above the %d bytes of hw.memsize", pages, size, total)
	}
	return v, nil
}

// swapUsed is vm.swapusage's used.
func swapUsed() (uint64, error) {
	b, err := unix.SysctlRaw("vm.swapusage")
	if err != nil {
		return 0, fmt.Errorf("sysctl vm.swapusage: %w", err)
	}
	return decodeSwap(b)
}

// kernelPageSize is the kernel's page size, vm.pagesize: the size of the pages host_statistics64
// counts. Not hw.pagesize, which is the calling task's: 4096 in a
// darwin/amd64 build that Rosetta translates on Apple silicon, whose kernel's pages are 16384
// bytes. A size of 0 is refused.
func kernelPageSize() (uint64, error) {
	size, err := sysctlUint("vm.pagesize")
	if err != nil {
		return 0, err
	}
	if size == 0 {
		return 0, errors.New("sysctl vm.pagesize gives 0")
	}
	return size, nil
}

// sysctlUint reads the sysctl name, an unsigned integer of four or eight bytes as the kernel
// gives it: hw.memsize is eight bytes, vm.pagesize four.
func sysctlUint(name string) (uint64, error) {
	b, err := unix.SysctlRaw(name)
	if err != nil {
		return 0, fmt.Errorf("sysctl %s: %w", name, err)
	}
	return decodeUint(name, b)
}

// decodeUint reads b, a native-endian unsigned integer of four or eight bytes; any other length is
// refused.
func decodeUint(name string, b []byte) (uint64, error) {
	switch len(b) {
	case 4:
		return uint64(binary.NativeEndian.Uint32(b)), nil
	case 8:
		return binary.NativeEndian.Uint64(b), nil
	}
	return 0, fmt.Errorf("sysctl %s gives %d bytes, not the 4 or 8 of an integer", name, len(b))
}

// xswUsageSize is the size of the kernel's struct xsw_usage: the uint64 total, avail and used, a
// uint32 page size and a boolean_t of whether swap is encrypted.
const xswUsageSize = 32

// decodeSwap reads a struct xsw_usage's used, at offset 16. A used above the total, at offset 0, is
// refused.
func decodeSwap(b []byte) (uint64, error) {
	if len(b) != xswUsageSize {
		return 0, fmt.Errorf("vm.swapusage gives %d bytes, not the %d of struct xsw_usage", len(b), xswUsageSize)
	}
	total, used := binary.NativeEndian.Uint64(b[0:]), binary.NativeEndian.Uint64(b[16:])
	if used > total {
		return 0, fmt.Errorf("vm.swapusage gives a used of %d bytes above its total of %d", used, total)
	}
	return used, nil
}

// timevalSize is the size of the kernel's struct timeval on the 64-bit systems macOS runs on: an
// int64 tv_sec, an int32 tv_usec and four bytes of padding.
const timevalSize = 16

// decodeBoot reads kern.boottime's struct timeval. A second count not above zero, or microseconds
// outside a second, are refused.
func decodeBoot(b []byte) (time.Time, error) {
	if len(b) != timevalSize {
		return time.Time{}, fmt.Errorf("kern.boottime gives %d bytes, not the %d of struct timeval", len(b), timevalSize)
	}
	// Read unsigned, a negative tv_sec or tv_usec is above math.MaxInt64 or 1e6, and refused.
	sec, usec := binary.NativeEndian.Uint64(b[0:]), binary.NativeEndian.Uint32(b[8:])
	if sec == 0 || sec > math.MaxInt64 || usec >= 1e6 {
		return time.Time{}, fmt.Errorf("kern.boottime gives { sec = %#x, usec = %#x }", sec, usec)
	}
	return time.Unix(int64(sec), int64(usec)*1e3), nil
}
