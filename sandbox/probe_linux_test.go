//go:build linux

package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// TestALongTMPDIRIsRefusedByNameAndAProbeFolderTakesItsPlace: under a TMPDIR whose real path is
// one byte past what the probe's socket paths fit in sun_path, the Linux kernel's holdOutside
// refuses with errProbePathLong, naming the folder and the length, and makes nothing there, where it
// bound nothing and answered a bare EINVAL before; the same TMPDIR with a probe folder that fits
// named makes the probe there, its sockets bound, and releases it. The longest TMPDIR that fits
// holds the probe as well. sunPath is the kernel's own: syscall's sockaddr_un holds that many bytes.
//
// What it costs when this fails: a caller whose TMPDIR is long is told only that no block could be
// set, and looks at the filter or Landlock's ABI, or has no folder of its own to give the probe.
func TestALongTMPDIRIsRefusedByNameAndAProbeFolderTakesItsPlace(t *testing.T) {
	// serial: sets TMPDIR for the process
	if n := len(syscall.RawSockaddrUnix{}.Path); n != sunPath {
		t.Fatalf("sun_path holds %d bytes here, and sunPath says %d", n, sunPath)
	}
	// A folder of the test's own under /tmp, short enough that the long names below fit in a name.
	base, err := os.MkdirTemp("/tmp", "p")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	if base, err = filepath.EvalSymlinks(base); err != nil {
		t.Fatal(err)
	}
	under := func(total int) string {
		p := filepath.Join(base, strings.Repeat("l", total-len(base)-1))
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	fits, long := under(sunPath-probeAdds-1), under(sunPath-probeAdds)
	if len(fits) != 85 || len(long) != 86 {
		t.Fatalf("the folders are %d and %d bytes, want 85 and 86", len(fits), len(long))
	}

	t.Setenv("TMPDIR", long)
	_, err = linuxKernel{}.holdOutside("")
	if !errors.Is(err, errProbePathLong) || !strings.Contains(err.Error(), "under "+strconv.Quote(long)+" it can reach 108 bytes, and 107 fit") {
		t.Errorf("holding the probe under a TMPDIR of 86 bytes: %v, want errProbePathLong naming it and 108 bytes", err)
	}
	if left, err := os.ReadDir(long); err != nil || len(left) != 0 {
		t.Errorf("the refused TMPDIR holds %d entries (%v), want none made", len(left), err)
	}

	for _, r := range []struct {
		claim, tmpdir, probe string
	}{
		{"a probe folder that fits, under a long TMPDIR", long, base},
		{"the longest TMPDIR that fits", fits, ""},
	} {
		t.Setenv("TMPDIR", r.tmpdir)
		h, err := linuxKernel{}.holdOutside(r.probe)
		if err != nil {
			t.Errorf("%s: %v, want the probe made", r.claim, err)
			continue
		}
		want := r.probe
		if want == "" {
			want = r.tmpdir
		}
		if filepath.Dir(h.dir) != want || h.stream < 0 || h.dgram < 0 {
			t.Errorf("%s: the probe is in %q with sockets %d and %d, want it in a folder of %q, both bound", r.claim, h.dir, h.stream, h.dgram, want)
		}
		if err := (linuxKernel{}).release(h); err != nil {
			t.Errorf("%s: releasing the probe: %v", r.claim, err)
		}
	}
}
