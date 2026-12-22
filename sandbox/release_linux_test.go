//go:build linux

package sandbox

import (
	"errors"
	"io/fs"
	"os"
	"testing"
)

// TestTheReleaseOfTheProbeLeavesNoGoroutineAndNoFolder: the probe's folder is
// released on the calling thread, or, for a block that holds the files, from a
// goroutine of its own on a thread Landlock has not restricted. Each is held to
// removing the folder, its sockets and its file, and to leaving no goroutine.
// The goroutine is named by its stack, not counted: one of another package's
// code started meanwhile is no leak of the release's, and the release's own is
// given settleWait to end.
//
// What it costs when this fails: every block leaves a goroutine waiting behind
// it, or a folder of sockets in the temporary folder, and nobody is told.
func TestTheReleaseOfTheProbeLeavesNoGoroutineAndNoFolder(t *testing.T) {
	// serial: reads every goroutine of the process, which a parallel test's would add to
	for _, r := range []struct {
		claim     string
		elsewhere bool
	}{
		{"on this thread", false},
		{"from another thread", true},
	} {
		h, err := linuxKernel{}.holdOutside("")
		if err != nil {
			t.Fatalf("%s: holding the probe: %v", r.claim, err)
		}
		if _, err := os.Stat(h.dir); err != nil {
			t.Fatalf("%s: the probe's folder %s is not there before the release: %v", r.claim, h.dir, err)
		}
		before := goroutines()
		if err := (linuxKernel{}).release(h, r.elsewhere); err != nil {
			t.Fatalf("%s: releasing the probe: %v", r.claim, err)
		}
		for _, g := range leftOver(t, before, settleWait(t)) {
			t.Errorf("%s: goroutine %s runs this package's code after the release:\n%s", r.claim, g.id, g.stack)
		}
		if _, err := os.Stat(h.dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: the probe's folder %s is still there after the release: %v", r.claim, h.dir, err)
		}
	}
}
