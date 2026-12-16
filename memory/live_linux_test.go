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

// TestThePageCountsAreUnreadOnLinux: on Linux Read's Free, Speculative, Inactive, Purgeable and
// External are nil, never a zero, and Unread has a line for each, naming it, in that order.
//
// What it costs when this fails: a caller on Linux reads a page count of 0, or one the kernel never
// gave, and sets its policy on a figure Linux does not keep.
func TestThePageCountsAreUnreadOnLinux(t *testing.T) {
	t.Parallel()
	r, err := Read()
	if err != nil {
		t.Fatal(err)
	}
	if r.Free != nil || r.Speculative != nil || r.Inactive != nil || r.Purgeable != nil || r.External != nil {
		t.Errorf("Read = %+v; want every page count nil, figures macOS alone gives", r)
	}
	var named []string
	for _, line := range r.Unread {
		if f, _, ok := strings.Cut(line, ": "); ok && strings.Contains(" Free Speculative Inactive Purgeable External ", " "+f+" ") {
			named = append(named, f)
		}
	}
	if strings.Join(named, " ") != "Free Speculative Inactive Purgeable External" {
		t.Errorf("Unread = %q; want one line for each page count, in order", r.Unread)
	}
}
