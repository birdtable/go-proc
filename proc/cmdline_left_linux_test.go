package proc

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the row tells a closed descriptor by fcntl, and plants a folder at its number by dup3
)

// TestCmdlinesALeftReadReadsNoOtherFileOnceCmdlinesReturns: a listing of /proc whose read of this
// process stalls past the bound returns with this process unread, and the proc mount's descriptor
// the read was begun with still open; where it was closed, a folder that holds a planted
// <pid>/cmdline is put at its number, as a later open could put any file. Once let go, the read
// gives this process's own arguments, os.Args, not the planted file's, and once it returns the
// descriptor is closed. The row is not parallel: it reads which descriptor numbers are open.
//
// What it costs when this fails: a read Cmdlines left reads through a descriptor number the caller
// has since given another file, and reads, or writes nothing but holds open, a file the caller never
// meant it to; or each left read leaks the proc mount's descriptor.
func TestCmdlinesALeftReadReadsNoOtherFileOnceCmdlinesReturns(t *testing.T) {
	self := os.Getpid()
	g := &readGate{bound: 100 * time.Millisecond, max: cmdlineReadsMax}
	release := make(chan struct{})
	type read struct {
		argv []string
		ok   bool
	}
	late := make(chan read, 1)
	var root atomic.Int64
	root.Store(-1)
	stall := func(r procRoot, pid int) ([]string, bool) {
		if pid != self {
			return readCmdline(r, pid)
		}
		root.Store(int64(r.fd))
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		select {
		case <-release:
		case <-timer.C:
		}
		argv, ok := readCmdline(r, pid)
		late <- read{argv, ok}
		return argv, ok
	}
	list, err := cmdlinesBelow(procFS{dir: procMount}, g, stall)
	fd := int(root.Load())
	if pids, ok := unreadOf(err); !ok || !slices.Contains(pids, self) || holds(list, self) || fd < 0 {
		close(release)
		g.ended.Wait()
		t.Fatalf("a listing whose read of this process stalls kept %d entries with %v; want this process %d unread", len(list), err, self)
	}
	plant := t.TempDir()
	if err := os.MkdirAll(filepath.Join(plant, strconv.Itoa(self)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plant, strconv.Itoa(self), "cmdline"), []byte("planted\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); errors.Is(err, unix.EBADF) { //nolint:gosec // G115: a descriptor number, not negative
		t.Errorf("Cmdlines returned with a read of this process left running and closed the proc mount's descriptor %d it reads through", fd)
		// The open takes the lowest number free, often fd itself, which Dup3 refuses as EINVAL: there
		// the folder is planted already.
		p, err := unix.Open(plant, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err == nil && p != fd {
			err = errors.Join(unix.Dup3(p, fd, unix.O_CLOEXEC), unix.Close(p))
		}
		if err != nil {
			t.Errorf("planting a folder at descriptor %d: %v", fd, err)
		}
		t.Cleanup(func() { _ = unix.Close(fd) }) //nolint:errcheck // the planted folder's descriptor, only read
	}
	close(release)
	got := <-late
	g.ended.Wait()
	if !got.ok || !slices.Equal(got.argv, os.Args) {
		t.Errorf("the left read of this process, once let go, gave %q, %t; want os.Args, %q", got.argv, got.ok, os.Args)
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); !errors.Is(err, unix.EBADF) && !t.Failed() { //nolint:gosec // G115: a descriptor number, not negative
		t.Errorf("the proc mount's descriptor %d is open once the listing and its left read both ended: %v; want it closed", fd, err)
	}
}
