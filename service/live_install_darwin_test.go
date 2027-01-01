//go:build live

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// installSteps is the steps of an Install of a changed plist over a label launchd holds: the disabled
// list and the label asked, the bootout, the wait for its end, the bootstrap, and the last question.
const installSteps = 6

// endedInstall runs this test's own binary to make Install of p and to be killed before step n of it,
// and gives the call it was killed before, and false when it was not killed, as Install took fewer.
func endedInstall(t *testing.T, p Plan, n int) (at string, ended bool) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "plan")
	if err := os.WriteFile(file, b, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), self, "-test.run=^"+t.Name()+"$", "install-and-end", file, strconv.Itoa(n))
	cmd.Env = append(os.Environ(), "TMPDIR="+t.TempDir()) // what a killed run leaves goes with the test
	out, err := cmd.CombinedOutput()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		if s, ok := exit.Sys().(syscall.WaitStatus); ok && s.Signaled() && s.Signal() == syscall.SIGKILL {
			call, rerr := os.ReadFile(file + ".at")
			if rerr != nil {
				t.Fatalf("the program that installs was killed before it came to step %d: %v\n%s", n, rerr, out)
			}
			return string(call), true
		}
	}
	if err != nil {
		t.Fatalf("the program that installs, to be killed before step %d: %v\n%s", n, err, out)
	}
	return "", false
}

// killOne sends SIGKILL to the process pid, and refuses a pid below 2, which kill(2) takes for a group,
// for every process, or for init.
func killOne(pid int) error {
	if pid < 2 {
		return fmt.Errorf("the pid %d names no one process a test may signal", pid)
	}
	return syscall.Kill(pid, syscall.SIGKILL)
}

// installsAndEnds is whether this run of the binary is endedInstall's, and then makes its Install, which
// kills this process before the step it was given. The prints of the wait after a bootout are one step,
// as their count differs from run to run.
func installsAndEnds(t *testing.T) bool {
	t.Helper()
	i := slices.Index(os.Args, "install-and-end")
	if i < 0 || len(os.Args) != i+3 {
		return false
	}
	file := os.Args[i+1]
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var p Plan
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(os.Args[i+2])
	if err != nil {
		t.Fatal(err)
	}
	h := here()
	h.folders = []string{filepath.Dir(p.Files[0].Path)}
	tool, step := realTool(), 0
	var last []string
	if err := install(t.Context(), h, p, func(ctx context.Context, argv []string) ([]byte, int, error) {
		if !slices.Equal(argv, last) {
			step++
		}
		if last = slices.Clone(argv); step == n {
			if err := os.WriteFile(file+".at", []byte(strings.Join(argv, " ")), 0o600); err != nil {
				return nil, 0, err
			}
			if err := killOne(os.Getpid()); err != nil {
				return nil, 0, err
			}
			time.Sleep(time.Minute) // the signal ends the process in it
		}
		return tool(ctx, argv)
	}); err != nil {
		t.Fatal(err)
	}
	return true
}

// TestAMadeUpServiceWhoseInstallIsKilledAtAnyStepIsInstalledByTheSameOne: built with -tags live, on
// launchd itself, a program that installs another program in the place of a made-up running service is
// killed before each step of it in turn. The same Install again, by another process, then has the
// service run the new program, with the new plist on disk. The installs go to and fro by turns.
//
// What it costs when this fails: a computer that goes down in an upgrade leaves the old program running,
// and each Install after it says that the new one is installed.
func TestAMadeUpServiceWhoseInstallIsKilledAtAnyStepIsInstalledByTheSameOne(t *testing.T) {
	t.Parallel()
	if installsAndEnds(t) {
		return
	}
	m := newLiveMove(t, "")
	was, changed, program, back := m.from, m.to, m.bundled, m.link
	for n := 1; ; n++ {
		at, ended := endedInstall(t, changed, n)
		if !ended {
			if n != installSteps+1 {
				t.Fatalf("an Install over a held label took %d steps, want %d", n-1, installSteps)
			}
			return
		}
		step := "an Install killed before " + at
		t.Log(step)
		if err := Install(t.Context(), changed, m.u.run); err != nil {
			t.Fatalf("after %s the same Install gave %v", step, err)
		}
		m.u.p = changed
		m.runsFrom(t, step+", made again,", program, 0)
		m.onDisk(t, step+", made again,", changed)
		was, changed, program, back = changed, was, back, program
	}
}

// TestAMadeUpServiceWhoseNewPlistIsRefusedRunsItsOldProgramAgain: built with -tags live, on launchd
// itself, an Install of another program in the place of a made-up running service, whose first launchctl
// bootstrap is answered with exit 5 and is not run, returns that error. The old program then runs again
// under another pid, with the old plist on disk. The same Install with nothing refused then has the
// service run the new program.
//
// What it costs when this fails: an upgrade that launchd refuses leaves the person with no service.
func TestAMadeUpServiceWhoseNewPlistIsRefusedRunsItsOldProgramAgain(t *testing.T) {
	t.Parallel()
	m := newLiveMove(t, "")
	pid, refused := m.u.now(t), false
	err := Install(t.Context(), m.to, func(ctx context.Context, argv []string) ([]byte, int, error) {
		if argv[1] == "bootstrap" && !refused {
			refused = true
			return []byte("Bootstrap failed: 5: Input/output error"), 5, nil
		}
		return m.u.run(ctx, argv)
	})
	if err == nil || !strings.Contains(err.Error(), "exited 5") || strings.Contains(err.Error(), "was not started again") {
		t.Fatalf("an Install whose bootstrap is refused gave %v, want an error that says it exited 5, and not that the old service is down", err)
	}
	pid = m.runsFrom(t, "a refused Install", m.link, pid)
	m.onDisk(t, "a refused Install", m.from)
	if err := Install(t.Context(), m.to, m.u.run); err != nil {
		t.Fatalf("the same Install, with nothing refused, gave %v", err)
	}
	m.u.p = m.to
	m.runsFrom(t, "the same Install", m.bundled, pid)
	m.onDisk(t, "the same Install", m.to)
}

// TestALiveServiceAtLoginWhoseInstallOnDemandIsKilledAtAnyStepWaitsAfterTheSameOne: built with -tags
// live, in launchd's login session, a program that installs on demand a made-up service that runs at
// login is killed before each step of it in turn. The same Install again, by another process, then has
// the service wait with no program run, and a connection is answered by a new run.
//
// What it costs when this fails: a person who sets a service to run on demand, on a computer that goes
// down in it, finds the program running on, and each Install after it says that it waits.
func TestALiveServiceAtLoginWhoseInstallOnDemandIsKilledAtAnyStepWaitsAfterTheSameOne(t *testing.T) {
	t.Parallel()
	if installsAndEnds(t) {
		return
	}
	r := newDemandRig(t, "")
	for n := 1; ; n++ {
		r.does(t, "Install at login", Install, r.login)
		listening(t, "Install at login", r.sock, r.name, r.log)
		r.reads(t, "Install at login", r.login, PhaseRunning)
		before := r.starts(t)
		at, ended := endedInstall(t, r.demand, n)
		if !ended {
			if n != installSteps+1 {
				t.Fatalf("an Install over a held label took %d steps, want %d", n-1, installSteps)
			}
			return
		}
		step := "an Install on demand killed before " + at
		t.Log(step)
		r.does(t, step+", made again", Install, r.demand)
		r.waits(t, step+", made again,")
		r.ran(t, step+", made again,", before)
		listening(t, step+", made again,", r.sock, r.name, r.log)
		r.ran(t, step+", made again, and a connection", before+1)
	}
}
