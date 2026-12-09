//go:build darwin

package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// spawnLoadWord, after the test binary's flags, makes TestAFailedSpawnUnderLoadReturnsItsError the
// row's child, which fails the spawns in a process of its own that its parent bounds.
const spawnLoadWord = "sandbox-spawnload"

// failedSpawns is how many spawns the row's child fails and shortSpawns how many under -short, sized
// by measure: with the spawn through syscall6, which gives up the P while runtime_BeforeExec holds the
// runtime's exec lock, the child at GOMAXPROCS=1 beside 4 spinning goroutines threw "stopm holding
// locks", then exited or hung in its own crash, in 5 of 20 runs of 50 spawns, 18 of 20 of 300, 19
// of 20 of 1000, 40 of 40 of 3000 and 40 of 40 of 10000. Through rawSyscall6 the 3000 take about
// 1 s on a Mac, and 1 to 3 s under -race at load 50, where 10000 took 3 to 10 s. The push tier's
// -short run fails 1000, under 1 s, to keep its budget, and is no proof.
//
// The child says each beatEvery spawns it has made, and its parent waits stallBound for each beat, not
// a bound on the whole: what the row proves is that each spawn returns, and a hang is a beat that never
// comes, while a slow runner beats slowly. On macos-26-intel, in the daily run with every package's
// tests beside it, the 3000 took 48 s and twice past 60 s, about 16 ms a spawn, so 1.6 s a beat; alone
// there they passed three times in one step of 72 s, the build with it. stallBound is 30 s, near 20
// times that slowest beat.
const (
	failedSpawns, shortSpawns = 3000, 1000
	beatEvery                 = 100
	stallBound                = 30 * time.Second
)

// TestAFailedSpawnUnderLoadReturnsItsError: on macOS, a child of the test, at GOMAXPROCS=1 with 4
// goroutines spinning, fails failedSpawns spawns (shortSpawns under -short) of a program that is
// not there, and each returns ENOENT; the parent waits stallBound for each beatEvery spawns, since a
// spawn that gives up its P while the runtime's exec lock is held throws "stopm holding locks" and
// the child then may hang rather than exit. The block spawns through rawSyscall6, which keeps the P,
// as syscall.Exec's own execve does.
//
// What it costs when this fails: a caller with busy goroutines whose Run fails at the spawn, a
// program removed or not executable, crashes and hangs, holding cores, where Run should return
// ErrNoBlock with the spawn's error.
func TestAFailedSpawnUnderLoadReturnsItsError(t *testing.T) {
	if slices.Contains(os.Args, spawnLoadWord) {
		n := failedSpawns
		if testing.Short() {
			n = shortSpawns
		}
		failSpawnsUnderLoad(t, n)
		return
	}
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(t.TempDir(), "out")
	out, err := os.Create(outPath)
	if err != nil {
		t.Fatal(err)
	}
	beats, beat, err := os.Pipe()
	if err != nil {
		_ = out.Close()
		t.Fatal(err)
	}
	defer beats.Close()
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}
	if v, ok := os.LookupEnv("GORACE"); ok {
		env = append(env, "GORACE="+v)
	}
	argv := []string{self, "-test.run=^TestAFailedSpawnUnderLoadReturnsItsError$", "-test.count=1", "-test.short=" + strconv.FormatBool(testing.Short()), spawnLoadWord}
	p, err := os.StartProcess(self, argv, &os.ProcAttr{Env: env, Files: []*os.File{nil, beat, out}}) //nolint:forbidigo // the row starts the test binary itself, as its child
	err = errors.Join(err, beat.Close(), out.Close())
	if err != nil {
		if p != nil {
			_ = p.Kill()
			_, _ = p.Wait()
		}
		t.Fatal(err)
	}
	made, stalled := heard(beats)
	if stalled {
		_ = p.Kill()
	}
	st, err := p.Wait()
	said, rerr := os.ReadFile(outPath)
	if err == nil {
		err = rerr
	}
	switch {
	case err != nil:
		t.Fatal(err)
	case stalled:
		t.Fatalf("the child made no %d more spawns within %v, after %d, failing its spawns under a load: %s", beatEvery, stallBound, made, tail(said))
	case !st.Success():
		t.Fatalf("the child failing its spawns under a load: %v, after %d spawns: %s", st, made, tail(said))
	}
}

// heard reads the child's beats from beats until it closes them, waiting stallBound for each, and
// gives how many spawns they say were made and whether one did not come in time.
func heard(beats *os.File) (made int, stalled bool) {
	buf := make([]byte, 64)
	for {
		if err := beats.SetReadDeadline(time.Now().Add(stallBound)); err != nil {
			return made, true
		}
		n, err := beats.Read(buf)
		made += n * beatEvery
		switch {
		case errors.Is(err, os.ErrDeadlineExceeded):
			return made, true
		case err != nil:
			return made, false
		}
	}
}

// failSpawnsUnderLoad is the row's child: at GOMAXPROCS=1, with 4 goroutines spinning, it fails n
// spawns of a program that is not there, writes a byte to stdout each beatEvery of them, and fails
// the test for each that gives anything but ENOENT.
func failSpawnsUnderLoad(t *testing.T, n int) {
	t.Helper()
	runtime.GOMAXPROCS(1)
	var stop atomic.Bool
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for !stop.Load() {
			}
		})
	}
	defer func() {
		stop.Store(true)
		wg.Wait()
	}()
	stdout := os.NewFile(1, "stdout")
	missing := filepath.Join(t.TempDir(), "no-program")
	enoent := func(string, []string, []string) error { return syscall.ENOENT }
	for i := range n {
		if err := spawnExec(enoent, missing, []string{missing}, nil); !errors.Is(err, syscall.ENOENT) {
			t.Fatalf("spawn %d of a program that is not there gave %v, want ENOENT", i, err)
		}
		if (i+1)%beatEvery == 0 {
			if _, err := stdout.Write([]byte{'.'}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// tail is the last 4 KiB of out, where a runtime's throw names its stack.
func tail(out []byte) []byte {
	if len(out) > 4096 {
		return out[len(out)-4096:]
	}
	return out
}
