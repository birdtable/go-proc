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
