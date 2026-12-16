package memory

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// run is what the program at path prints given args, run by the test through proc: the package
// itself runs no program.
func run(t *testing.T, path string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	res, err := proc.Run(ctx, proc.Cmd{Path: path, Args: args, Timeout: 30 * time.Second, MaxOutput: 1 << 16, Drain: 10 * time.Second})
	if err != nil || res.Code != 0 {
		t.Fatalf("%s %q: code %d, %v\n%s", path, args, res.Code, err, res.Stderr)
	}
	return string(res.Stdout)
}

// vmStatPageSize is vm_stat's first line, "Mach Virtual Memory Statistics: (page size of 16384
// bytes)".
var vmStatPageSize = regexp.MustCompile(`\(page size of (\d+) bytes\)`)

// vmStatAvailable is vm_stat's free, purgeable and file-backed pages times its page size: its free
// line leaves out the speculative pages, and its file-backed line holds them.
func vmStatAvailable(t *testing.T) uint64 {
	t.Helper()
	out := run(t, "/usr/bin/vm_stat")
	m := vmStatPageSize.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("vm_stat printed no page size:\n%s", out)
	}
	size, err := strconv.ParseUint(m[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"Pages free": true, "Pages purgeable": true, "File-backed pages": true}
	var pages uint64
	for line := range strings.Lines(out) {
		key, val, ok := strings.Cut(line, ":")
		if !ok || !want[key] {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(val), "."), 10, 64)
		if err != nil {
			t.Fatalf("vm_stat: %q: %v", line, err)
		}
		pages += n
		delete(want, key)
	}
	if len(want) > 0 {
		t.Fatalf("vm_stat printed no line for %v:\n%s", want, out)
	}
	return pages * size
}

// TestReadGivesTheSystemsOwnFigures: Read's Total is what `sysctl -n hw.memsize` prints; its
// Available lies within 5% of vm_stat's free, purgeable and file-backed pages times its page
// size, read just after; its Pressure is known, with a Level of 1, 2 or 4; and every
// figure is read, with no Unread line. Memory moves between the two reads, so a run that misses
// tries again, three times in all.
//
// What it costs when this fails: Read's figures are not the kernel's, and a caller that holds its
// work until memory is free holds it at the wrong figure, or never.
func TestReadGivesTheSystemsOwnFigures(t *testing.T) {
	t.Parallel()
	total, err := strconv.ParseUint(strings.TrimSpace(run(t, "/usr/sbin/sysctl", "-n", "hw.memsize")), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	var miss string
	for range 3 {
		r, err := Read()
		if err != nil {
			t.Fatal(err)
		}
		avail := vmStatAvailable(t)
		if r.Total != total {
			t.Fatalf("Total = %d; sysctl -n hw.memsize prints %d", r.Total, total)
		}
		if len(r.Unread) != 0 || r.Available == nil || r.InUse == nil || r.Free == nil || r.Speculative == nil || r.Inactive == nil || r.Purgeable == nil || r.External == nil || r.SwapUsed == nil || r.Boot.IsZero() || !r.Pressure.Known {
			t.Fatalf("Read = %+v; want every figure read", r)
		}
		if l := r.Pressure.Level; l != 1 && l != 2 && l != 4 {
			t.Fatalf("Pressure.Level = %d; want 1, 2 or 4", l)
		}
		if diff := max(*r.Available, avail) - min(*r.Available, avail); float64(diff) <= 0.05*float64(avail) {
			return
		}
		miss = "Available = " + strconv.FormatUint(*r.Available, 10) + "; vm_stat just after gives " + strconv.FormatUint(avail, 10)
	}
	t.Fatal(miss)
}

// vmStatInUse is vm_stat's anonymous pages less its purgeable ones, with its wired-down pages and
// the pages occupied by the compressor, times its page size, the sum Activity Monitor calls Memory
// Used, and the wired pages times the page size alone.
func vmStatInUse(t *testing.T) (inUse, wired uint64) {
	t.Helper()
	out := run(t, "/usr/bin/vm_stat")
	m := vmStatPageSize.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("vm_stat printed no page size:\n%s", out)
	}
	size, err := strconv.ParseUint(m[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	pages := map[string]uint64{}
	for line := range strings.Lines(out) {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch key {
		case "Anonymous pages", "Pages purgeable", "Pages wired down", "Pages occupied by compressor":
			n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(val), "."), 10, 64)
			if err != nil {
				t.Fatalf("vm_stat: %q: %v", line, err)
			}
			pages[key] = n
		}
	}
	if len(pages) != 4 {
		t.Fatalf("vm_stat printed only %v of its anonymous, purgeable, wired and compressor lines:\n%s", pages, out)
	}
	sum := pages["Anonymous pages"] - pages["Pages purgeable"] + pages["Pages wired down"] + pages["Pages occupied by compressor"]
	return sum * size, pages["Pages wired down"] * size
}

// TestInUseIsActivityMonitorsMemoryUsed: Read's InUse is set, at least the wired pages' bytes and
// at most the Total, and within 10% of vm_stat's anonymous less purgeable, wired and compressor
// pages times its page size, read just after. Memory moves between the two reads, so a run that
// misses tries again, three times in all.
//
// What it costs when this fails: InUse on macOS is not the Memory Used the Mac shows, or is unread,
// and a caller shows another figure, or hides its memory card.
func TestInUseIsActivityMonitorsMemoryUsed(t *testing.T) {
	t.Parallel()
	var miss string
	for range 3 {
		r, err := Read()
		if err != nil {
			t.Fatal(err)
		}
		if r.InUse == nil {
			t.Fatalf("InUse is nil; Unread %q", r.Unread)
		}
		want, wired := vmStatInUse(t)
		got := *r.InUse
		if got < wired || got > r.Total {
			miss = "InUse = " + strconv.FormatUint(got, 10) + "; want at least the wired " + strconv.FormatUint(wired, 10) + " and at most the Total " + strconv.FormatUint(r.Total, 10)
			continue
		}
		if diff := max(got, want) - min(got, want); float64(diff) <= 0.10*float64(want) {
			return
		}
		miss = "InUse = " + strconv.FormatUint(got, 10) + "; vm_stat just after gives " + strconv.FormatUint(want, 10)
	}
	t.Fatal(miss)
}

// TestThePageSizeIsTheKernelsAsVmStatGivesIt: kernelPageSize is the page size vm_stat prints, the
// kernel's, in a native build and in a darwin/amd64 build that Rosetta translates, where the
// task's hw.pagesize is 4096 and vm_stat still prints 16384.
//
// What it costs when this fails: Available and InUse multiply the kernel's page counts by another
// page size, and under Rosetta read a quarter of the memory the Mac shows.
func TestThePageSizeIsTheKernelsAsVmStatGivesIt(t *testing.T) {
	t.Parallel()
	got, err := kernelPageSize()
	if err != nil {
		t.Fatal(err)
	}
	out := run(t, "/usr/bin/vm_stat")
	m := vmStatPageSize.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("vm_stat printed no page size:\n%s", out)
	}
	if want := m[1]; strconv.FormatUint(got, 10) != want {
		t.Errorf("kernelPageSize = %d; vm_stat gives %s", got, want)
	}
}

// vmStatInactive is vm_stat's inactive pages times its page size.
func vmStatInactive(t *testing.T) uint64 {
	t.Helper()
	out := run(t, "/usr/bin/vm_stat")
	m := vmStatPageSize.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("vm_stat printed no page size:\n%s", out)
	}
	size, err := strconv.ParseUint(m[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(out) {
		if key, val, ok := strings.Cut(line, ":"); ok && key == "Pages inactive" {
			n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(val), "."), 10, 64)
			if err != nil {
				t.Fatalf("vm_stat: %q: %v", line, err)
			}
			return n * size
		}
	}
	t.Fatalf("vm_stat printed no inactive line:\n%s", out)
	return 0
}

// TestAvailableIsFreePurgeableAndExternalFromOneSnapshot: Read's Available is exactly its Free,
// Purgeable and External, read by the one call, with the Speculative pages, which External holds,
// not added again: Speculative is at most External. Its Inactive is above 0, at most the Total,
// counted in no other figure, and within 5% of vm_stat's inactive pages times its page size, read
// just after. Memory moves between the two reads, so a run that misses tries again, three times in
// all.
//
// What it costs when this fails: Available on macOS counts the speculative pages twice, or is not
// the sum of the page counts beside it, or Inactive is not the kernel's, and a caller that sets its
// own policy on the parts sets it on figures read at other moments, or wrong.
func TestAvailableIsFreePurgeableAndExternalFromOneSnapshot(t *testing.T) {
	t.Parallel()
	var miss string
	for range 3 {
		r, err := Read()
		if err != nil {
			t.Fatal(err)
		}
		if r.Available == nil || r.Free == nil || r.Speculative == nil || r.Inactive == nil || r.Purgeable == nil || r.External == nil {
			t.Fatalf("Read = %+v; want Available and the page counts read", r)
		}
		want := vmStatInactive(t)
		switch got := *r.Inactive; {
		case *r.Available != *r.Free+*r.Purgeable+*r.External:
			t.Fatalf("Available = %d; want Free %d + Purgeable %d + External %d", *r.Available, *r.Free, *r.Purgeable, *r.External)
		case *r.Speculative > *r.External:
			t.Fatalf("Speculative = %d is above External %d, which holds it", *r.Speculative, *r.External)
		case got == 0 || got > r.Total:
			t.Fatalf("Inactive = %d; want above 0 and at most the Total %d", got, r.Total)
		case float64(max(got, want)-min(got, want)) > 0.05*float64(want):
			miss = "Inactive = " + strconv.FormatUint(got, 10) + "; vm_stat just after gives " + strconv.FormatUint(want, 10)
		default:
			return
		}
	}
	t.Fatal(miss)
}
