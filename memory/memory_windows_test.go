package memory

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestReadGivesWindowsOwnFigures: on Windows Read gives a Total above 0, an Available at most the
// Total, a SwapUsed, a Boot before now, a Pressure that is not Known and nil page counts, with six
// lines in Unread, one for each page count and Pressure's, and no other.
//
// What it costs when this fails: a caller on Windows reads a machine with no memory, more free than
// it has, or a swap or a boot made up, and holds its work at the wrong figure, or never.
func TestReadGivesWindowsOwnFigures(t *testing.T) {
	t.Parallel()
	r, err := Read()
	if err != nil {
		t.Fatal(err)
	}
	if r.Total == 0 {
		t.Errorf("Total = 0")
	}
	if r.Available == nil || *r.Available > r.Total {
		t.Errorf("Available = %v; want one at most the Total of %d", r.Available, r.Total)
	}
	if r.SwapUsed == nil {
		t.Errorf("SwapUsed is nil")
	}
	if r.Boot.IsZero() || !r.Boot.Before(time.Now()) {
		t.Errorf("Boot = %v; want a time before now", r.Boot)
	}
	if r.Pressure != (Pressure{}) {
		t.Errorf("Pressure = %+v; want it not Known, every field zero", r.Pressure)
	}
	if r.Free != nil || r.Speculative != nil || r.Inactive != nil || r.Purgeable != nil || r.External != nil {
		t.Errorf("Read = %+v; want every page count nil, figures macOS alone gives", r)
	}
	var named []string
	for _, line := range r.Unread {
		f, _, _ := strings.Cut(line, ": ")
		named = append(named, f)
	}
	if strings.Join(named, " ") != "Free Speculative Inactive Purgeable External Pressure" {
		t.Errorf("Unread = %q; want a line for each page count and Pressure's, in order, and no other", r.Unread)
	}
}

// TestTheCallsAreLoadedFromTheSystemFolder: the DLL whose calls Read declares itself is loaded from
// the system folder alone.
//
// What it costs when this fails: a kernel32.dll planted in the program's folder, or in the folder
// it runs in, is loaded in its place and gives Read its figures.
func TestTheCallsAreLoadedFromTheSystemFolder(t *testing.T) {
	t.Parallel()
	if !kernel32().System {
		t.Errorf("kernel32 is loaded by the search path, not from the system folder alone")
	}
}

// TestFromStatusRefusesAZeroTotalAndLeavesAnAvailableAboveItUnread: fromStatus gives Total and
// Available from MEMORYSTATUSEX, refuses a Total of 0, and leaves an Available above the Total nil,
// with its line in Unread.
//
// What it costs when this fails: a caller reads a machine with no memory, or more available than it
// has, from a status Windows gave wrong.
func TestFromStatusRefusesAZeroTotalAndLeavesAnAvailableAboveItUnread(t *testing.T) {
	t.Parallel()
	r, err := fromStatus(memoryStatusEx{totalPhys: 16 << 30, availPhys: 9 << 30})
	if err != nil || r.Total != 16<<30 || r.Available == nil || *r.Available != 9<<30 || len(r.Unread) != 0 {
		t.Errorf("fromStatus(16 GiB, 9 GiB) = %+v, %v; want Total 16 GiB, Available 9 GiB", r, err)
	}
	if r, err := fromStatus(memoryStatusEx{availPhys: 1 << 30}); err == nil {
		t.Errorf("a Total of 0 gives %+v", r)
	}
	r, err = fromStatus(memoryStatusEx{totalPhys: 1 << 30, availPhys: 2 << 30})
	if err != nil || r.Available != nil || r.InUse != nil || len(r.Unread) != 2 ||
		!strings.HasPrefix(r.Unread[0], "Available: ") || !strings.HasPrefix(r.Unread[1], "InUse: ") {
		t.Errorf("an Available above the Total gives Available %s, InUse %s, Unread %q, %v; want Available and InUse nil, with a line each",
			figure(r.Available), figure(r.InUse), r.Unread, err)
	}
}

// TestFromStatusGivesInUseAsTotalLessAvailable: a MEMORYSTATUSEX of a ullTotalPhys of 16 GiB and a
// ullAvailPhys of 9 GiB gives an InUse of 7 GiB, and one whose ullAvailPhys is the whole Total an
// InUse of 0.
//
// What it costs when this fails: InUse on Windows is not what Task Manager counts as in use, and a
// caller shows a memory used that is not the machine's.
func TestFromStatusGivesInUseAsTotalLessAvailable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ total, avail, want uint64 }{
		{16 << 30, 9 << 30, 7 << 30},
		{16 << 30, 16 << 30, 0},
	} {
		r, err := fromStatus(memoryStatusEx{totalPhys: tc.total, availPhys: tc.avail})
		if err != nil || r.InUse == nil || *r.InUse != tc.want || len(r.Unread) != 0 {
			t.Errorf("fromStatus(%d, %d) gives InUse %s, Unread %q, %v; want InUse %d", tc.total, tc.avail, figure(r.InUse), r.Unread, err, tc.want)
		}
	}
}

// pageFile is one SYSTEM_PAGEFILE_INFORMATION entry as the kernel lays it out, its name's bytes
// after the fixed part.
func pageFile(next, total, inUse uint32, name int) []byte {
	b := make([]byte, int(pageFileEntry)+name)
	binary.NativeEndian.PutUint32(b[0:], next)
	binary.NativeEndian.PutUint32(b[4:], total)
	binary.NativeEndian.PutUint32(b[8:], inUse)
	return b
}

// TestDecodePageFilesAddsEachEntrysPagesInUse: decodePageFiles adds TotalInUse over the entries,
// each at its NextEntryOffset, reads no entry as no page file, and refuses an entry cut short, an
// offset inside its entry's fixed part or past the buffer, and an in use above its TotalSize.
//
// What it costs when this fails: SwapUsed counts one page file of several, or a figure read past
// the buffer, and a caller reads a machine deep in its page files as one using none.
func TestDecodePageFilesAddsEachEntrysPagesInUse(t *testing.T) {
	t.Parallel()
	first := uint32(pageFileEntry) + 40
	two := slices.Concat(pageFile(first, 1000, 300, 40), pageFile(0, 500, 20, 40))
	for _, tc := range []struct {
		name string
		b    []byte
		want uint64
		ok   bool
	}{
		{"no page file", nil, 0, true},
		{"one", pageFile(0, 1000, 300, 40), 300, true},
		{"two", two, 320, true},
		{"cut short", pageFile(0, 1000, 300, 0)[:pageFileEntry-1], 0, false},
		{"second cut short", two[:len(two)-40-1], 0, false},
		{"offset inside the fixed part", pageFile(8, 1000, 300, 40), 0, false},
		{"offset past the buffer", pageFile(math.MaxUint32, 1000, 300, 40), 0, false},
		{"offset at the buffer's end", pageFile(first, 1000, 300, 40), 0, false},
		{"in use above the total", pageFile(0, 100, 101, 40), 0, false},
	} {
		got, err := decodePageFiles(tc.b)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("%s: decodePageFiles = %d, %v; want %d, ok %v", tc.name, got, err, tc.want, tc.ok)
		}
	}
}

// TestSwapBytesRefusesAZeroPageSizeAndAnOverflow: swapBytes multiplies the pages by the page size,
// and refuses a page size of 0 and a product past 64 bits.
//
// What it costs when this fails: a machine with its page files in use reads as using none, or a
// count Windows gives wrong wraps round to a small figure.
func TestSwapBytesRefusesAZeroPageSizeAndAnOverflow(t *testing.T) {
	t.Parallel()
	if got, err := swapBytes(320, 4096); err != nil || got != 320*4096 {
		t.Errorf("swapBytes(320, 4096) = %d, %v; want %d", got, err, 320*4096)
	}
	if got, err := swapBytes(320, 0); err == nil {
		t.Errorf("a page size of 0 gives %d", got)
	}
	if got, err := swapBytes(1<<40, 1<<30); err == nil {
		t.Errorf("a product past 64 bits gives %d", got)
	}
}

// TestBootAtIsNowLessTheTickCount: bootAt is now less the time since boot, with no monotonic
// reading, and refuses a time since boot not above zero.
//
// What it costs when this fails: Boot is now, or after it, and a caller that asks whether the
// machine rebooted since a mark is told it did, or never.
func TestBootAtIsNowLessTheTickCount(t *testing.T) {
	t.Parallel()
	now := time.Now()
	got, err := bootAt(now, 90*time.Minute)
	if want := now.Round(0).Add(-90 * time.Minute); err != nil || got != want {
		t.Errorf("bootAt(now, 90m) = %v, %v; want %v", got, err, want)
	}
	for _, since := range []time.Duration{0, -time.Millisecond} {
		if got, err := bootAt(now, since); err == nil {
			t.Errorf("a time since boot of %v gives %v", since, got)
		}
	}
}
