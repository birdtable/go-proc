//go:build linux

package sandbox

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"testing"
)

// heldUnder is the probe made in a folder of the test's own, short enough for its sockets' paths,
// and that folder.
func heldUnder(t *testing.T) (held, string) {
	t.Helper()
	under, err := os.MkdirTemp("/tmp", "p")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(under) })
	h, err := linuxKernel{}.holdOutside(under)
	if err != nil {
		t.Fatalf("holding the probe: %v", err)
	}
	return h, under
}

// entries is how many names the folder dir holds.
func entries(t *testing.T, dir string) int {
	t.Helper()
	in, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(in)
}

// TestTheReleaseOfTheProbeLeavesNoFolderAndNoDescriptor: the probe is released with its folder in
// place, as Run does, and after unlink removed it, as RunHolding does. Unlink leaves nothing in the
// folder the probe's was made in, and after each release that is so and every descriptor the
// probe held is closed.
//
// What it costs when this fails: every block leaves a folder of sockets in the temporary folder, or
// each refused run a descriptor open in its caller, and nobody is told.
func TestTheReleaseOfTheProbeLeavesNoFolderAndNoDescriptor(t *testing.T) {
	// serial: reads descriptors by number, which a parallel test could open again
	for _, r := range []struct {
		claim  string
		unlink bool
		fds    int
	}{
		{"with its folder in place", false, 2},
		{"with its folder removed", true, 5},
	} {
		h, under := heldUnder(t)
		if got := entries(t, under); got != 1 {
			t.Fatalf("%s: %d names before the release, want the probe's folder alone", r.claim, got)
		}
		if r.unlink {
			var err error
			if h, err = (linuxKernel{}).unlink(h); err != nil {
				t.Fatalf("%s: unlinking the probe: %v", r.claim, err)
			}
			if got := entries(t, under); got != 0 {
				t.Errorf("%s: %d names after unlink, want none", r.claim, got)
			}
		}
		var fds []int
		for _, fd := range append([]int{h.stream, h.dgram}, h.names[:]...) {
			if fd >= 0 {
				fds = append(fds, fd)
			}
		}
		if len(fds) != r.fds {
			t.Fatalf("%s: the probe holds the descriptors %v, want %d", r.claim, fds, r.fds)
		}
		if err := (linuxKernel{}).release(h); err != nil {
			t.Fatalf("%s: releasing the probe: %v", r.claim, err)
		}
		if got := entries(t, under); got != 0 {
			t.Errorf("%s: %d names after the release, want none", r.claim, got)
		}
		for _, fd := range fds {
			if _, err := os.Lstat("/proc/self/fd/" + strconv.Itoa(fd)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s: descriptor %d after the release: %v, want it closed", r.claim, fd, err)
			}
		}
	}
}
