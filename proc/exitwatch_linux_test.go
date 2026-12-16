//go:build linux

package proc

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

// lockedThread is the id of a thread of this process that is not its first, held by a goroutine
// locked to it until the test ends. A goroutine may lock the first thread itself, which it then
// holds, so the next one locks another.
func lockedThread(t *testing.T) int {
	t.Helper()
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	for range 2 {
		tids := make(chan string)
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			self, err := os.Readlink("/proc/thread-self")
			if err != nil {
				self = err.Error()
			}
			tids <- filepath.Base(self)
			<-done
		}()
		got := <-tids
		tid, err := strconv.Atoi(got)
		if err != nil {
			t.Fatalf("/proc/thread-self: %s", got)
		}
		if tid != os.Getpid() {
			return tid
		}
	}
	t.Fatal("no thread of this process other than its first was locked")
	return 0
}

func TestWatchExitsAThreadIdIsRefusedNotAnExit(t *testing.T) {
	t.Parallel()
	tid := lockedThread(t)
	w, _ := exitWatcher(t)
	if err := w.Add(tid); err == nil {
		t.Fatalf("Add of thread %d of the running process %d was taken", tid, os.Getpid())
	}
	if err := w.Add(0); err != nil {
		t.Fatal(err)
	}
	if e := nextExit(t, w, longEnough); e.PID != 0 {
		t.Fatalf("thread %d: got %+v, want no Exit before pid 0's", tid, e)
	}
}
