package memory

import (
	"encoding/binary"
	"math"
	"testing"
	"time"
)

// TestDecodeUintTakesFourOrEightBytes: decodeUint reads a native-endian integer of four or eight
// bytes, as the kernel gives the page counts, and refuses every other length.
//
// What it costs when this fails: a page count the kernel widens to eight bytes in a later macOS,
// as vm.page_purgeable_count already is, makes Available unread, or a short buffer is read past.
func TestDecodeUintTakesFourOrEightBytes(t *testing.T) {
	t.Parallel()
	four, eight := binary.NativeEndian.AppendUint32(nil, 0x8ce98), binary.NativeEndian.AppendUint64(nil, 1<<36)
	for _, tc := range []struct {
		name string
		b    []byte
		want uint64
		ok   bool
	}{
		{"four bytes", four, 0x8ce98, true},
		{"eight bytes", eight, 1 << 36, true},
		{"none", nil, 0, false},
		{"two bytes", four[:2], 0, false},
		{"twelve bytes", append(eight, four...), 0, false},
	} {
		got, err := decodeUint("vm.test", tc.b)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("%s: decodeUint = %d, %v; want %d, ok %v", tc.name, got, err, tc.want, tc.ok)
		}
	}
}

// xswUsage is a struct xsw_usage as the kernel lays it out, cut to size.
func xswUsage(total, avail, used uint64, size int) []byte {
	b := make([]byte, max(size, xswUsageSize))
	binary.NativeEndian.PutUint64(b[0:], total)
	binary.NativeEndian.PutUint64(b[8:], avail)
	binary.NativeEndian.PutUint64(b[16:], used)
	binary.NativeEndian.PutUint32(b[24:], 16384)
	return b[:size]
}

// TestDecodeSwapReadsUsedAtItsOffset: decodeSwap reads xsu_used, the third field, refuses a struct
// of another size, and refuses a used above the total.
//
// What it costs when this fails: SwapUsed is the swap's total or what is free of it, and a caller
// reads a machine deep in swap as one using none.
func TestDecodeSwapReadsUsedAtItsOffset(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		b    []byte
		want uint64
		ok   bool
	}{
		{"used of total", xswUsage(3<<30, 2<<30, 1<<30, 32), 1 << 30, true},
		{"no swap", xswUsage(0, 0, 0, 32), 0, true},
		{"24 bytes", xswUsage(3<<30, 2<<30, 1<<30, 24), 0, false},
		{"40 bytes", xswUsage(3<<30, 2<<30, 1<<30, 40), 0, false},
		{"used above total", xswUsage(1<<30, 0, 2<<30, 32), 0, false},
	} {
		got, err := decodeSwap(tc.b)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("%s: decodeSwap = %d, %v; want %d, ok %v", tc.name, got, err, tc.want, tc.ok)
		}
	}
}

// timeval is a struct timeval as the kernel lays it out, cut to size.
func timeval(sec int64, usec int32, size int) []byte {
	b := make([]byte, max(size, timevalSize))
	binary.NativeEndian.PutUint64(b[0:], uint64(sec))
	binary.NativeEndian.PutUint32(b[8:], uint32(usec))
	return b[:size]
}

// TestDecodeBootReadsSecondsAndMicroseconds: decodeBoot reads a struct timeval to the microsecond,
// and refuses another size, a second count not above zero and microseconds outside a second.
//
// What it costs when this fails: Boot is 1970, or a time off by the padding, and a caller that
// asks whether the machine rebooted since a mark is told it did, or never.
func TestDecodeBootReadsSecondsAndMicroseconds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		b    []byte
		want time.Time
		ok   bool
	}{
		{"a boot", timeval(1795257544, 202270, 16), time.Unix(1795257544, 202270000), true},
		{"8 bytes", timeval(1795257544, 0, 8), time.Time{}, false},
		{"24 bytes", timeval(1795257544, 0, 24), time.Time{}, false},
		{"second zero", timeval(0, 5, 16), time.Time{}, false},
		{"seconds negative", timeval(-1, 0, 16), time.Time{}, false},
		{"a second of microseconds", timeval(1795257544, 1e6, 16), time.Time{}, false},
		{"microseconds negative", timeval(1795257544, -1, 16), time.Time{}, false},
	} {
		got, err := decodeBoot(tc.b)
		if (err == nil) != tc.ok || !got.Equal(tc.want) {
			t.Errorf("%s: decodeBoot = %v, %v; want %v, ok %v", tc.name, got, err, tc.want, tc.ok)
		}
	}
}

// TestAvailableBytesRefusesAnOverflow: availableBytes adds the page counts and multiplies by the
// page size, and refuses a sum or a product past 64 bits.
//
// What it costs when this fails: a count the kernel gives wrong wraps round to a small figure, and
// a caller reads a machine as short of memory that is not.
func TestAvailableBytesRefusesAnOverflow(t *testing.T) {
	t.Parallel()
	if got, err := availableBytes([4]uint64{1, 2, 3, 4}, 16384); err != nil || got != 10*16384 {
		t.Errorf("availableBytes = %d, %v; want %d", got, err, 10*16384)
	}
	if got, err := availableBytes([4]uint64{math.MaxUint64, 1, 0, 0}, 1); err == nil {
		t.Errorf("a sum past 64 bits gives %d", got)
	}
	if got, err := availableBytes([4]uint64{1 << 40, 0, 0, 0}, 1<<30); err == nil {
		t.Errorf("a product past 64 bits gives %d", got)
	}
}

// vmStatistics64 is a struct vm_statistics64's first vmStatistics64Size bytes as the kernel lays
// them out, with the four page counts decodeInUse reads set and every other field all ones, so a
// read at a wrong offset is far off. The offsets are <mach/vm_statistics.h>'s own, written out
// here and not taken from the code's constants, so a constant that is off is red.
func vmStatistics64(wire, purgeable, compressor, internal uint32) []byte {
	b := make([]byte, 152) // HOST_VM_INFO64_REV1_COUNT integer_t
	for i := range b {
		b[i] = 0xff
	}
	binary.NativeEndian.PutUint32(b[12:], wire)        // wire_count
	binary.NativeEndian.PutUint32(b[88:], purgeable)   // purgeable_count
	binary.NativeEndian.PutUint32(b[128:], compressor) // compressor_page_count
	binary.NativeEndian.PutUint32(b[140:], internal)   // internal_page_count
	return b
}

// TestDecodeInUseAddsAppWiredAndCompressedPages: decodeInUse reads wire_count at offset 12,
// purgeable_count at 88, compressor_page_count at 128 and internal_page_count at 140, and gives
// (internal - purgeable + wire + compressor) pages times the page size: 2,395,106 internal, 12,049
// purgeable, 296,450 wired and 321,727 compressor pages of 16 KiB are 3,001,234 pages, 49,172,217,856
// bytes. It refuses a struct of another length, purgeable pages above the internal ones, a page
// size of 0, a figure above the total and one past 64 bits.
//
// What it costs when this fails: InUse on macOS is read from the wrong fields, counts purgeable or
// file-backed pages Activity Monitor leaves out, or wraps round, and a caller shows a memory used
// that is not the one the Mac shows.
func TestDecodeInUseAddsAppWiredAndCompressedPages(t *testing.T) {
	t.Parallel()
	const total = 64 << 30
	b := vmStatistics64(296450, 12049, 321727, 2395106)
	if got, err := decodeInUse(b, 16384, total); err != nil || got != 49172217856 {
		t.Errorf("decodeInUse = %d, %v; want 49172217856", got, err)
	}
	for _, tc := range []struct {
		name        string
		b           []byte
		size, total uint64
	}{
		{"a struct cut short", b[:vmStatistics64Size-4], 16384, total},
		{"a struct too long", append(b, 0, 0, 0, 0), 16384, total},
		{"purgeable above internal", vmStatistics64(1, 11, 1, 10), 16384, total},
		{"a page size of 0", b, 0, total},
		{"above the total", b, 16384, 49172217856 - 1},
		{"past 64 bits", vmStatistics64(1<<32-1, 0, 1<<32-1, 1<<32-1), 1 << 40, 1<<64 - 1},
	} {
		if got, err := decodeInUse(tc.b, tc.size, tc.total); err == nil {
			t.Errorf("%s: decodeInUse = %d; want it refused", tc.name, got)
		}
	}
}

// TestHostStatisticsRefusesNoPortAKernErrorAndAShortCount: hostStatistics gives the struct's bytes
// a call fills with KERN_SUCCESS and the count asked for; it refuses no port before any call, and
// refuses a kern_return_t of KERN_INVALID_ARGUMENT (4) or KERN_FAILURE (5), and a count below the 38
// asked for, as a macOS before the struct's rev1 gives.
//
// What it costs when this fails: a failed or short host_statistics64 gives InUse from a struct the
// kernel never filled, all or half zero, and a caller shows a Mac that uses almost no memory.
func TestHostStatisticsRefusesNoPortAKernErrorAndAShortCount(t *testing.T) {
	t.Parallel()
	fill := func(kr int32, gave uint32) func(uint32, *vmStats, *uint32) int32 {
		return func(_ uint32, s *vmStats, count *uint32) int32 {
			if *count != hostVMInfo64Count {
				t.Errorf("asked for %d integers; want %d", *count, hostVMInfo64Count)
			}
			s[1] = 0x0102030405060708
			*count = gave
			return kr
		}
	}
	b, err := hostStatistics(7, fill(0, hostVMInfo64Count))
	if err != nil || len(b) != vmStatistics64Size || binary.NativeEndian.Uint64(b[8:]) != 0x0102030405060708 {
		t.Errorf("hostStatistics = %d bytes, %v; want the %d bytes the call filled", len(b), err, vmStatistics64Size)
	}
	called := false
	if _, err := hostStatistics(0, func(uint32, *vmStats, *uint32) int32 { called = true; return 0 }); err == nil || called {
		t.Errorf("no port: err %v, called %v; want it refused before the call", err, called)
	}
	for _, tc := range []struct {
		name string
		kr   int32
		gave uint32
	}{
		{"KERN_INVALID_ARGUMENT", 4, hostVMInfo64Count},
		{"KERN_FAILURE", 5, hostVMInfo64Count},
		{"a rev0 count", 0, 30},
		{"no count", 0, 0},
	} {
		if b, err := hostStatistics(7, fill(tc.kr, tc.gave)); err == nil {
			t.Errorf("%s: hostStatistics = %d bytes; want it refused", tc.name, len(b))
		}
	}
}

// vmStatisticsQueues is a struct vm_statistics64's first vmStatistics64Size bytes, as
// vmStatistics64 lays them out, with free_count at offset 0, active_count at 4 and inactive_count
// at 8 set and every other field all ones. The offsets are <mach/vm_statistics.h>'s own, written
// out here.
func vmStatisticsQueues(free, active, inactive uint32) []byte {
	b := vmStatistics64(1<<32-1, 1<<32-1, 1<<32-1, 1<<32-1)
	binary.NativeEndian.PutUint32(b[0:], free)     // free_count, the speculative pages within it
	binary.NativeEndian.PutUint32(b[4:], active)   // active_count
	binary.NativeEndian.PutUint32(b[8:], inactive) // inactive_count
	return b
}

// TestDecodeReclaimableAddsFreeActiveAndInactivePages: decodeReclaimable reads free_count at offset
// 0, active_count at 4 and inactive_count at 8, and gives their sum times the page size, every
// other field left out: 61,957 free, 1,308,293 active and 1,297,947 inactive pages of 16 KiB are
// 2,668,197 pages, 43,715,739,648 bytes, and the inactive pages alone give their own bytes. It
// refuses a struct of another length, a page size of 0, a figure above the total and one past 64
// bits.
//
// What it costs when this fails: Reclaimable on macOS leaves out the inactive pages the kernel
// gives back before its pressure rises, counts the wired or compressed ones, or wraps round, and a
// caller holds its work while the Mac has memory to give, or starts it when it has none.
func TestDecodeReclaimableAddsFreeActiveAndInactivePages(t *testing.T) {
	t.Parallel()
	const total = 64 << 30
	b := vmStatisticsQueues(61957, 1308293, 1297947)
	if got, err := decodeReclaimable(b, 16384, total); err != nil || got != 43715739648 {
		t.Errorf("decodeReclaimable = %d, %v; want 43715739648", got, err)
	}
	if got, err := decodeReclaimable(vmStatisticsQueues(0, 0, 1297947), 16384, total); err != nil || got != 1297947*16384 {
		t.Errorf("the inactive pages alone: decodeReclaimable = %d, %v; want %d", got, err, 1297947*16384)
	}
	for _, tc := range []struct {
		name        string
		b           []byte
		size, total uint64
	}{
		{"a struct cut short", b[:vmStatistics64Size-4], 16384, total},
		{"a struct too long", append(b, 0, 0, 0, 0), 16384, total},
		{"a page size of 0", b, 0, total},
		{"above the total", b, 16384, 43715739648 - 1},
		{"past 64 bits", vmStatisticsQueues(1<<32-1, 1<<32-1, 1<<32-1), 1 << 40, 1<<64 - 1},
	} {
		if got, err := decodeReclaimable(tc.b, tc.size, tc.total); err == nil {
			t.Errorf("%s: decodeReclaimable = %d; want it refused", tc.name, got)
		}
	}
}
