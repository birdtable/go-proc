//go:build windows

package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the tests read the jobs a process is made in, and its console, by the calls Windows makes and reads them with
)

// TestAProcessIsMadeInItsJobs: born makes a program in each job it is given, by CreateProcess's
// job list, before its first instruction. The program is made running, not suspended, and nothing
// after born puts it in a job, so a program that reads itself in both jobs was made there.
//
// What it costs when this fails: a program on Windows runs outside the job that ends it, and a
// caller killed as it starts leaves it running in no job, as before this release.
func TestAProcessIsMadeInItsJobs(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	names := []string{jobName(), jobName()}
	var jobs []windows.Handle
	for _, name := range names {
		job, err := createJob(name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = windows.CloseHandle(job) })
		if err := killOnClose(job, true, false); err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, job)
	}
	out := filepath.Join(t.TempDir(), "out")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd := &process{Path: exe, Args: append([]string{exe, helperMode + "in-job"}, names...), Stdout: f, Stderr: f}
	l, err := born(cmd, jobs...)
	if err != nil {
		t.Fatal(err)
	}
	state, err := l.Wait()
	if err != nil {
		t.Fatal(err)
	}
	said, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	want := names[0] + " yes\n" + names[1] + " yes\n"
	if state.ExitCode() != 0 || string(said) != want {
		t.Errorf("the program made in two jobs exited %d and wrote %q, want 0 and %q", state.ExitCode(), said, want)
	}
}

// TestALeaderIsKilledWaitedAndReleased: Start's Leader on Windows answers as an *os.Process does
// there. Its Pid is the leader's, Signal refuses any signal but os.Kill with EWINDOWS, Kill ends it
// with exit code 1, Wait reaps it once, and Kill after the reap, or after Release, is EINVAL.
//
// What it costs when this fails: a caller that moved from Tree.Leader as an *os.Process to the
// Leader finds a method that answers otherwise, and kills, waits or signals wrongly.
func TestALeaderIsKilledWaitedAndReleased(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	start := func() Tree {
		t.Helper()
		tree, err := Start(Detached{Path: exe, Args: []string{helperMode + "hold"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = Stop(tree.ID) })
		return tree
	}
	tree := start()
	if pid := tree.Leader.Pid(); pid <= 0 || !alive(pid) {
		t.Errorf("the leader's Pid is %d, want the pid of the program Start started", pid)
	}
	if err := tree.Leader.Signal(os.Interrupt); !errors.Is(err, syscall.EWINDOWS) {
		t.Errorf("Signal(os.Interrupt) is %v, want EWINDOWS", err)
	}
	if err := tree.Leader.Kill(); err != nil {
		t.Errorf("Kill of a running leader: %v", err)
	}
	state, err := tree.Leader.Wait()
	if err != nil || state.ExitCode() != 1 {
		t.Errorf("Wait after Kill gave %v and %v, want exit code 1", state, err)
	}
	if _, err := tree.Leader.Wait(); err == nil {
		t.Error("a second Wait gave no error")
	}
	if err := tree.Leader.Kill(); !errors.Is(err, syscall.EINVAL) {
		t.Errorf("Kill of a reaped leader is %v, want EINVAL", err)
	}
	if err := tree.Leader.Signal(os.Kill); !errors.Is(err, syscall.EINVAL) {
		t.Errorf("Signal(os.Kill) of a reaped leader is %v, want EINVAL", err)
	}

	released := start()
	if err := released.Leader.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if err := released.Leader.Kill(); !errors.Is(err, syscall.EINVAL) {
		t.Errorf("Kill of a released leader is %v, want EINVAL", err)
	}
	if _, err := released.Leader.Wait(); err == nil {
		t.Error("Wait of a released leader gave no error")
	}
	if err := Stop(released.ID); err != nil {
		t.Errorf("Stop of the tree whose leader was released: %v, want its job ended", err)
	}
}

// TestADroppedLeaderClosesItsHandleOnce: a Leader dropped with neither a Wait that reaped nor a
// Release closes its handle when it is collected, as an *os.Process closes its own, and a Leader
// released closes it at the Release and never again. Each Leader holds a handle to this process,
// closed by a closer that counts its closes and then closes it as windows.CloseHandle does; half
// are dropped, half released, and the collector runs until every Leader is collected.
//
// What it costs when this fails: a caller that starts trees and keeps only their IDs holds a
// process handle for each start for its whole life, and with it the exited leader's process object
// and pid; or a handle is closed twice, and the second close ends one this process opened since
// under the same value.
func TestADroppedLeaderClosesItsHandleOnce(t *testing.T) {
	t.Parallel()
	const leaders = 200
	closes := make([]atomic.Int32, leaders)
	collected := make([]atomic.Bool, leaders)
	events := make(chan struct{}, 3*leaders) // a close or a collection, each; room for a close too many
	for i := range leaders {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, windows.GetCurrentProcessId())
		if err != nil {
			t.Fatal(err)
		}
		p, err := os.FindProcess(os.Getpid())
		if err != nil {
			t.Fatal(errors.Join(err, windows.CloseHandle(h)))
		}
		l := newLeader(p, h, func(h windows.Handle) error {
			closes[i].Add(1)
			events <- struct{}{}
			return windows.CloseHandle(h)
		})
		runtime.AddCleanup(l, func(i int) {
			collected[i].Store(true)
			events <- struct{}{}
		}, i)
		if i%2 == 1 {
			if err := l.Release(); err != nil {
				t.Fatalf("Release of Leader %d: %v", i, err)
			}
		}
	}
	// Each Leader closes its handle once and is collected once: two events a Leader. The collector
	// runs again on each tick, as a Leader still held on a stack at one collection is found at a later.
	gc := time.NewTicker(10 * time.Millisecond)
	defer gc.Stop()
	deadline := time.After(10 * time.Second)
	runtime.GC()
	for got := 0; got < 2*leaders; {
		select {
		case <-events:
			got++
		case <-gc.C:
			runtime.GC()
		case <-deadline:
			got = 2 * leaders // the counts below say which Leader is short
		}
	}
	for i := range leaders {
		how := "released"
		if i%2 == 0 {
			how = "dropped"
		}
		if n := closes[i].Load(); n != 1 || !collected[i].Load() {
			t.Errorf("the %s Leader %d closed its handle %d times, collected %v, want once and collected", how, i, n, collected[i].Load())
		}
	}
}

// alive is whether process pid runs now, as createdAt reads it.
func alive(pid int) bool {
	_, live, err := createdAt(pid)
	return err == nil && live
}

// TestBornStartsAProgramAsExecDoes: born passes a program what exec.Cmd's Start passes it, read
// back by the program itself: its arguments, quoted as Windows reads them; its folder, with a Path
// relative to Dir; its environment, a name given twice in two cases kept once, and SYSTEMROOT added;
// its stdin; its stdout and stderr, apart and the same file; its console, under each set of creation
// flags Run, Start and Foreground use and none; and its exit code.
//
// What it costs when this fails: a program Run, Start or Foreground starts on Windows sees another
// folder, environment, argument, standard handle or console than exec.Cmd gave it before this
// release, and does otherwise.
func TestBornStartsAProgramAsExecDoes(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "readback.exe"), b, 0o700); err != nil {
		t.Fatal(err)
	}
	stdin := filepath.Join(dir, "stdin")
	if err := os.WriteFile(stdin, []byte("from stdin\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("sub", "readback.exe")
	args := []string{path, helperMode + "readback", "two words", `a "quote"`, `back\slash\`, ""}
	env := []string{"PROC_READBACK=one", "Proc_ReadBack=two", "PROC_OTHER=x y"}
	for _, flags := range []uint32{
		windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
		windows.CREATE_NEW_PROCESS_GROUP,
		windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
		0,
	} {
		for _, same := range []bool{false, true} {
			name := fmt.Sprintf("flags %#x, stderr as stdout %v", flags, same)
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				run := func(by string, start func(*process) (int, error)) string {
					t.Helper()
					in, err := os.Open(stdin)
					if err != nil {
						t.Fatal(err)
					}
					defer in.Close()
					outPath, errPath := filepath.Join(t.TempDir(), "out"), ""
					out, err := os.Create(outPath)
					if err != nil {
						t.Fatal(err)
					}
					defer out.Close()
					stderr := out
					if !same {
						errPath = filepath.Join(t.TempDir(), "err")
						if stderr, err = os.Create(errPath); err != nil {
							t.Fatal(err)
						}
						defer stderr.Close()
					}
					cmd := &process{Path: path, Args: args, Dir: dir, Env: env, Stdin: in, Stdout: out, Stderr: stderr,
						SysProcAttr: &syscall.SysProcAttr{CreationFlags: flags}}
					code, err := start(cmd)
					if err != nil {
						t.Fatalf("%s: %v", by, err)
					}
					said := []string{fmt.Sprintf("exit %d\n", code)}
					for _, p := range []string{outPath, errPath} {
						if p == "" {
							continue
						}
						b, err := os.ReadFile(p)
						if err != nil {
							t.Fatal(err)
						}
						said = append(said, string(b))
					}
					return strings.Join(said, "--\n")
				}
				byExec := run("exec", func(cmd *process) (int, error) {
					if err := startTestProcess(cmd); err != nil {
						return 0, err
					}
					err := cmd.Wait()
					if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
						return exit.ExitCode(), nil
					}
					return 0, err
				})
				byBorn := run("born", func(cmd *process) (int, error) {
					job, err := killingJob("readback's job", false)
					if err != nil {
						return 0, err
					}
					defer windows.CloseHandle(job)
					l, err := born(cmd, job)
					if err != nil {
						return 0, err
					}
					state, err := l.Wait()
					if err != nil {
						return 0, err
					}
					return state.ExitCode(), nil
				})
				if byBorn != byExec {
					t.Errorf("born gave the program\n%s\nexec gave it\n%s", byBorn, byExec)
				}
				if !strings.HasPrefix(byExec, "exit 3\n") || !strings.Contains(byExec, "cwd "+dir+"\n") || !strings.Contains(byExec, `"Proc_ReadBack=two"`) {
					t.Errorf("exec gave the program\n%s\nwant exit 3, the folder %s, and the later of the two names", byExec, dir)
				}
			})
		}
	}
}

// TestAWindowsBeforeTenIsRefused: a Windows older than 10 cannot make a process in a job, and
// every start there is refused before anything starts, as a system that cannot hold the run as
// asked: ErrRefused, ErrNotHeld and errors.ErrUnsupported. Windows 10 is not refused, nor is the
// Windows the test runs on.
//
// What it costs when this fails: on an older Windows a program starts in no job, or the refusal
// reads as the caller's own error.
func TestAWindowsBeforeTenIsRefused(t *testing.T) {
	t.Parallel()
	err := olderThanJobList(6)
	for _, want := range []error{ErrRefused, ErrNotHeld, errors.ErrUnsupported} {
		if !errors.Is(err, want) {
			t.Errorf("Windows 6 is refused with %v, want it to match %v", err, want)
		}
	}
	if err := olderThanJobList(10); err != nil {
		t.Errorf("Windows 10 is refused: %v", err)
	}
	if err := oldWindows(); err != nil {
		t.Errorf("the Windows the test runs on is refused: %v", err)
	}
}
