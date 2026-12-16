package memory

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// procField is the number on the line of /proc/<file> that starts with key, its first field after
// the key, read by the test itself.
func procField(t *testing.T, file, key string) uint64 {
	t.Helper()
	b, err := os.ReadFile("/proc/" + file)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == key {
			v, err := strconv.ParseUint(f[1], 10, 64)
			if err != nil {
				t.Fatalf("/proc/%s: %q: %v", file, line, err)
			}
			return v
		}
	}
	t.Fatalf("/proc/%s has no %s line", file, key)
	return 0
}

// TestReadGivesProcsOwnFigures: Read's Total is MemTotal times 1024 as the test reads
// /proc/meminfo; its Available lies within 5% of MemAvailable times 1024, read just after; and its
// Boot is /proc/stat's btime. Memory moves between the two reads, so a run that misses tries
// again, three times in all.
//
// What it costs when this fails: Read's figures are not the kernel's, and a caller that holds its
// work until memory is free holds it at the wrong figure, or never.
func TestReadGivesProcsOwnFigures(t *testing.T) {
	t.Parallel()
	var miss string
	for range 3 {
		r, err := Read()
		if err != nil {
			t.Fatal(err)
		}
		total, avail := procField(t, "meminfo", "MemTotal:")*1024, procField(t, "meminfo", "MemAvailable:")*1024
		if r.Total != total {
			t.Fatalf("Total = %d; /proc/meminfo's MemTotal gives %d", r.Total, total)
		}
		if want := time.Unix(int64(procField(t, "stat", "btime")), 0); !r.Boot.Equal(want) {
			t.Fatalf("Boot = %v; /proc/stat's btime gives %v (Unread %q)", r.Boot, want, r.Unread)
		}
		if r.Available == nil {
			t.Fatalf("Available is nil; Unread %q", r.Unread)
		}
		if diff := max(*r.Available, avail) - min(*r.Available, avail); float64(diff) <= 0.05*float64(avail) {
			return
		}
		miss = "Available = " + strconv.FormatUint(*r.Available, 10) + "; /proc/meminfo's MemAvailable just after gives " + strconv.FormatUint(avail, 10)
	}
	t.Fatal(miss)
}

// TestReclaimableIsUnreadOnLinux: on Linux Read's Reclaimable is nil, never a zero, and Unread has
// its line, which names the field.
//
// What it costs when this fails: a caller on Linux reads a Reclaimable of 0, or one the kernel never
// gave, and holds its work on a machine with memory to spare, or never.
func TestReclaimableIsUnreadOnLinux(t *testing.T) {
	t.Parallel()
	r, err := Read()
	if err != nil {
		t.Fatal(err)
	}
	if r.Reclaimable != nil {
		t.Errorf("Reclaimable = %d; want it nil, a figure macOS alone gives", *r.Reclaimable)
	}
	n := 0
	for _, line := range r.Unread {
		if strings.HasPrefix(line, "Reclaimable: ") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("Unread = %q; want one line naming Reclaimable", r.Unread)
	}
}
