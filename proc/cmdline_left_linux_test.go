package proc

import (
	"context"
	"errors"
	"fmt"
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
func TestCmdlinesALeftReadReadsNoOtherFileOnceCmdlinesReturns(t *testing.T) { //nolint:paralleltest // serial: it reads which descriptor numbers are open, and plants a folder at one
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
	// mount is the proc mount's descriptor's file, as the stalled read holds it: the row tells that
	// descriptor by its file, not its number alone, which another open can take.
	var mount atomic.Pointer[unix.Stat_t]
	stall := func(r procRoot, pid int) ([]string, bool) {
		if pid != self {
			return readCmdline(r, pid)
		}
		var st unix.Stat_t
		if unix.Fstat(r.fd, &st) == nil {
			mount.Store(&st)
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
	list, err := cmdlinesBelow(context.Background(), procFS{dir: procMount}, g, stall)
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
	held := mount.Load()
	if held == nil {
		close(release)
		g.ended.Wait()
		t.Fatalf("the stalled read could not stat the proc mount's descriptor %d it was begun with", fd)
	}
	// mountAt is whether fd is the proc mount's descriptor the stalled read held, and fstat's error,
	// EBADF where fd is closed.
	mountAt := func() (bool, error) {
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return false, fmt.Errorf("fstat of descriptor %d: %w", fd, err)
		}
		return st.Dev == held.Dev && st.Ino == held.Ino, nil
	}
	if same, err := mountAt(); !same {
		t.Errorf("Cmdlines returned with a read of this process left running, and the proc mount's descriptor %d it reads through is not that mount's (%v)", fd, err)
	}
	if _, err := mountAt(); errors.Is(err, unix.EBADF) {
		// The open takes the lowest number free, often fd itself, which Dup3 refuses as EINVAL: there
		// the folder is planted already.
		p, err := unix.Open(plant, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err == nil && p != fd {
			err = errors.Join(unix.Dup3(p, fd, unix.O_CLOEXEC), unix.Close(p))
		}
		if err != nil {
			t.Errorf("planting a folder at descriptor %d: %v", fd, err)
		}
		t.Cleanup(func() { _ = unix.Close(fd) })
	}
	close(release)
	got := <-late
	g.ended.Wait()
	if !got.ok || !slices.Equal(got.argv, os.Args) {
		t.Errorf("the left read of this process, once let go, gave %q, %t; want os.Args, %q", got.argv, got.ok, os.Args)
	}
	if same, _ := mountAt(); same && !t.Failed() {
		t.Errorf("the proc mount's descriptor %d is open once the listing and its left read both ended; want it closed", fd)
	}
}
