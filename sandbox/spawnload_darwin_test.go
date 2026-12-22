//go:build darwin

package sandbox

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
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
// The child says each beatEvery spawns it has made on its descriptor beatFD, so that its stdout and
// stderr keep its own messages, and its parent waits stallBound for each beat, not a bound on the
// whole: what the row proves is that each spawn returns, and a hang is a beat that never comes,
// while a slow runner beats slowly. On macos-26-intel, in the daily run with every package's
// tests beside it, the 3000 took 48 s and twice past 60 s, about 16 ms a spawn, so 1.6 s a beat; alone
// there they passed three times in one step of 72 s, the build with it. stallBound is 30 s, near 20
// times that slowest beat.
const (
	failedSpawns, shortSpawns = 3000, 1000
	beatEvery                 = 100
	beatFD                    = 3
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
		failSpawnsUnderLoad(t, n, spawnFailAt(t))
		return
	}
	t.Parallel()
	made, stalled, st, said := spawnLoad(t, -1)
	switch {
	case stalled:
		t.Fatalf("the child made no %d more spawns within %v, after %d, failing its spawns under a load: %s", beatEvery, stallBound, made, tail(said))
	case !st.Success():
		t.Fatalf("the child failing its spawns under a load: %v, after %d spawns: %s", st, made, tail(said))
	}
}

// TestASpawnLoadChildThatFailsSaysAtWhichSpawnAndWhy: the row's child, told to fail its spawn 250
// as a spawn whose open-file limit cannot be put back fails, ends unsuccessfully, its parent counts
// the 200 spawns it beat for, no more, and what the child said names spawn 250 and the failure.
//
// What it costs when this fails: a row that fails says a wrong count and loses the child's own
// reason, so the one who reads it chases a hang that is not there.
func TestASpawnLoadChildThatFailsSaysAtWhichSpawnAndWhy(t *testing.T) {
	t.Parallel()
	const at = 250
	made, stalled, st, said := spawnLoad(t, at)
	if stalled || st.Success() || made != at/beatEvery*beatEvery ||
		!bytes.Contains(said, fmt.Appendf(nil, "spawn %d of a program that is not there gave", at)) ||
		!bytes.Contains(said, []byte(errSpawnFailAt.Error())) {
		t.Errorf("a child told to fail its spawn %d: stalled %v, %v, after %d spawns, saying %q; want it to fail after %d, naming spawn %d and %q", at, stalled, st, made, tail(said), at/beatEvery*beatEvery, at, errSpawnFailAt)
	}
}

// spawnFailAtWord, followed by a spawn's index, makes the row's child fail that spawn with
// errSpawnFailAt, so that what its parent says of a failing child can be checked.
const spawnFailAtWord = "sandbox-spawnload-failat="

// errSpawnFailAt is the failure the child gives its spawn spawnFailAtWord names.
var errSpawnFailAt = errors.New("the failure the row asked the child for")

// spawnLoad starts the test binary as the row's child, failing its spawn failAt when it is 0 or
// more, and gives how many spawns its beats said were made, whether a beat did not come in time, how
// the child ended and what it said on stdout and stderr.
func spawnLoad(t *testing.T, failAt int) (made int, stalled bool, st *os.ProcessState, said []byte) {
	t.Helper()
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
	if failAt >= 0 {
		argv = append(argv, spawnFailAtWord+strconv.Itoa(failAt))
	}
	p, err := os.StartProcess(self, argv, &os.ProcAttr{Env: env, Files: []*os.File{nil, out, out, beat}}) //nolint:forbidigo // the row starts the test binary itself, as its child
	err = errors.Join(err, beat.Close(), out.Close())
	if err != nil {
		if p != nil {
			_ = p.Kill()
			_, _ = p.Wait()
		}
		t.Fatal(err)
	}
	made, stalled = heard(beats)
	if stalled {
		_ = p.Kill()
	}
	st, err = p.Wait()
	if err != nil {
		t.Fatal(err)
	}
	said, err = os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	return made, stalled, st, said
}

// spawnFailAt is the spawn the child's arguments tell it to fail, or -1 when they name none.
func spawnFailAt(t *testing.T) int {
	t.Helper()
	for _, a := range os.Args {
		if v, ok := strings.CutPrefix(a, spawnFailAtWord); ok {
			n, err := strconv.Atoi(v)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	return -1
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
// spawns of a program that is not there, the one at failAt with errSpawnFailAt, writes a byte to
// beatFD each beatEvery of them, and fails the test for each that gives anything but ENOENT.
func failSpawnsUnderLoad(t *testing.T, n, failAt int) {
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
	beat := os.NewFile(beatFD, "beats")
	missing := filepath.Join(t.TempDir(), "no-program")
	enoent := func(string, []string, []string) error { return syscall.ENOENT }
	failed := func(string, []string, []string) error { return errSpawnFailAt }
	for i := range n {
		exec := enoent
		if i == failAt {
			exec = failed
		}
		if err := spawnExec(exec, spawnCloexecDefault, missing, []string{missing}, nil); !errors.Is(err, syscall.ENOENT) {
			t.Fatalf("spawn %d of a program that is not there gave %v, want ENOENT", i, err)
		}
		if (i+1)%beatEvery == 0 {
			if _, err := beat.Write([]byte{'.'}); err != nil {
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
