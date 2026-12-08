package memory

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/procfs"
)

// planted is a proc folder in a temp folder of the test's own holding files, each by its path in
// the folder, read through fromProc.
func planted(t *testing.T, files map[string]string) (Reading, error) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fs, err := procfs.NewFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	return fromProc(fs)
}

const (
	meminfo = "MemTotal:       16384 kB\nMemFree:         1024 kB\nMemAvailable:    8192 kB\nSwapTotal:       4096 kB\nSwapFree:        3072 kB\n"
	stat    = "cpu  1 2 3 4 5 6 7 8 9 10\nbtime 1795257544\nprocesses 100\n"
	psi     = "some avg10=1.50 avg60=0.75 avg300=0.25 total=123\nfull avg10=0.50 avg60=0.25 avg300=0.10 total=45\n"
)

// TestAFolderWithNoPressureGivesTheRestAndOneUnreadLine: a folder with meminfo and stat and no
// pressure/memory, as a kernel built without PSI or booted with psi=0 keeps, gives Pressure.Known
// false and one Unread line, which names the pressure, beside a Total, Available, SwapUsed and Boot
// read from the files.
//
// What it costs when this fails: a machine without PSI gets an error for its whole memory, or a
// pressure of zero that a caller reads as no pressure at all.
func TestAFolderWithNoPressureGivesTheRestAndOneUnreadLine(t *testing.T) {
	t.Parallel()
	r, err := planted(t, map[string]string{"meminfo": meminfo, "stat": stat})
	if err != nil {
		t.Fatal(err)
	}
	if r.Pressure != (Pressure{}) {
		t.Errorf("Pressure = %+v; want the zero Pressure, Known false", r.Pressure)
	}
	if len(r.Unread) != 1 || !strings.HasPrefix(r.Unread[0], "Pressure: ") {
		t.Errorf("Unread = %q; want one line, naming Pressure", r.Unread)
	}
	if r.Total != 16384*1024 || r.Available == nil || *r.Available != 8192*1024 ||
		r.SwapUsed == nil || *r.SwapUsed != 1024*1024 || !r.Boot.Equal(time.Unix(1795257544, 0)) {
		t.Errorf("Read = %+v; want Total %d, Available %d, SwapUsed %d and Boot at 1795257544", r, 16384*1024, 8192*1024, 1024*1024)
	}
}

// TestAMeminfoWithNoMemAvailableGivesANilAvailable: a meminfo with no MemAvailable line, as a
// kernel before 3.14 keeps, gives a nil Available and a nil InUse, with an Unread line naming each,
// never a 0.
//
// What it costs when this fails: a caller reads 0 bytes available on an old kernel and holds
// every job forever, or reads a figure made up from MemFree.
func TestAMeminfoWithNoMemAvailableGivesANilAvailable(t *testing.T) {
	t.Parallel()
	r, err := planted(t, map[string]string{
		"meminfo": strings.Replace(meminfo, "MemAvailable:    8192 kB\n", "", 1), "stat": stat, "pressure/memory": psi,
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.Available != nil || r.InUse != nil {
		t.Errorf("Available = %s, InUse = %s; want both nil", figure(r.Available), figure(r.InUse))
	}
	if len(r.Unread) != 2 || !strings.HasPrefix(r.Unread[0], "Available: ") || !strings.HasPrefix(r.Unread[1], "InUse: ") {
		t.Errorf("Unread = %q; want two lines, naming Available and then InUse", r.Unread)
	}
}

// TestInUseIsMemTotalLessMemAvailable: a meminfo of a MemTotal of 16384 kB and a MemAvailable of
// 8192 kB gives an InUse of 8192 KiB, MemTotal less MemAvailable; a MemAvailable above the MemTotal
// gives a nil InUse with its line in Unread.
//
// What it costs when this fails: InUse on Linux is not what free(1) and top count, or wraps round to
// sixteen exabytes, and a caller shows a memory used that is not the machine's.
func TestInUseIsMemTotalLessMemAvailable(t *testing.T) {
	t.Parallel()
	r, err := planted(t, map[string]string{"meminfo": meminfo, "stat": stat, "pressure/memory": psi})
	if err != nil {
		t.Fatal(err)
	}
	if r.InUse == nil || *r.InUse != 8192*1024 || len(r.Unread) != 0 {
		t.Errorf("InUse = %s, Unread %q; want %d and none", figure(r.InUse), r.Unread, 8192*1024)
	}
	r, err = planted(t, map[string]string{
		"meminfo": strings.Replace(meminfo, "MemAvailable:    8192 kB", "MemAvailable:   20000 kB", 1), "stat": stat, "pressure/memory": psi,
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.InUse != nil || !slices.ContainsFunc(r.Unread, func(s string) bool { return strings.HasPrefix(s, "InUse: ") }) {
		t.Errorf("a MemAvailable above the MemTotal gives InUse %s, Unread %q; want nil, with its line", figure(r.InUse), r.Unread)
	}
}

// TestEachFigureOfThePlantedFolderIsRead: a folder with every file gives each figure, the pressure's
// some and full avg10 among them, and no Unread line; a SwapFree above SwapTotal, and a stat with
// no btime, are each left unset with a line.
//
// What it costs when this fails: a caller reads a pressure from the wrong line, or a swap that
// wrapped round to sixteen exabytes, or a boot of 1970.
func TestEachFigureOfThePlantedFolderIsRead(t *testing.T) {
	t.Parallel()
	r, err := planted(t, map[string]string{"meminfo": meminfo, "stat": stat, "pressure/memory": psi})
	if err != nil {
		t.Fatal(err)
	}
	if want := (Pressure{Known: true, Some10: 1.5, Full10: 0.5}); r.Pressure != want || len(r.Unread) != 0 {
		t.Errorf("Pressure = %+v, Unread %q; want %+v and none", r.Pressure, r.Unread, want)
	}
	r, err = planted(t, map[string]string{
		"meminfo": strings.Replace(meminfo, "SwapFree:        3072 kB", "SwapFree:        5000 kB", 1),
		"stat":    strings.Replace(stat, "btime 1795257544\n", "", 1), "pressure/memory": psi,
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.SwapUsed != nil || !r.Boot.IsZero() || len(r.Unread) != 2 ||
		!strings.HasPrefix(r.Unread[0], "SwapUsed: ") || !strings.HasPrefix(r.Unread[1], "Boot: ") {
		t.Errorf("Read = %+v; want a nil SwapUsed, a zero Boot and a line for each", r)
	}
}

// TestAMeminfoWithNoMemTotalIsAnError: a meminfo with no MemTotal, or none at all, is an error, not
// a Reading with a Total of 0.
//
// What it costs when this fails: a caller reads a machine of no memory and takes every figure
// beside it for a share of nothing.
func TestAMeminfoWithNoMemTotalIsAnError(t *testing.T) {
	t.Parallel()
	for name, files := range map[string]map[string]string{
		"no MemTotal line": {"meminfo": strings.Replace(meminfo, "MemTotal:       16384 kB\n", "", 1), "stat": stat},
		"no meminfo":       {"stat": stat},
	} {
		if r, err := planted(t, files); err == nil {
			t.Errorf("%s: Read = %+v with no error", name, r)
		}
	}
}
