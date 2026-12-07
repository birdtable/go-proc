//go:build live

package service

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// taskState is the State Task Scheduler gives the task name, as PowerShell's Get-ScheduledTask
// prints its enum's name: Ready, Running, Disabled or Queued.
func taskState(t *testing.T, run Runner, name string) string {
	t.Helper()
	out, code, err := run(t.Context(), []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "(Get-ScheduledTask -TaskName '" + name + "').State"})
	if err != nil || code != 0 {
		t.Fatalf("Get-ScheduledTask %s: exit %d, %v: %s", name, code, err, bytes.TrimSpace(out))
	}
	return strings.TrimSpace(string(out))
}

// taskWhen waits up to 20 seconds, every 100ms, for the task's State to be running or not, as
// want says, and fails the test with the last State read otherwise.
func taskWhen(t *testing.T, run Runner, name, step string, want bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		state := taskState(t, run, name)
		if (state == "Running") == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after %s the task's State is %s for 20 seconds; want running %t", step, state, want)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// goneWhen waits up to 20 seconds, every 100ms, for ps to no longer list pid, and fails the test
// otherwise.
func goneWhen(t *testing.T, run Runner, pid int, step string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for running(t, run, pid) {
		if time.Now().After(deadline) {
			t.Fatalf("after %s the unit's program %d is still listed after 20 seconds", step, pid)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// TestAMadeUpUnitIsStoppedKeptAndStartedAgainByTheSystemsOwnTool: built with -tags live, on this
// system's own tool in the user's scope, Stop of a made-up unit the system does not hold is an
// error. Installed and running (on macOS a job with RunAtLoad and KeepAlive, which launchd would run
// again were its program only ended), it is stopped: its program ends and is not run again, Query
// reads it installed and enabled, on Linux not active, Detail reads PhaseStopped with no pid on
// Linux and macOS, on Windows the task's State is not Running, and its file is on disk as the plan
// wrote it. A Stop again succeeds. Start runs it again: a program with another pid on Linux and
// macOS, the task Running on Windows. It is removed after the test whatever the test found. On a
// system with no tool Stop is ErrAbsent.
//
// What it costs when this fails: a stopped unit's program runs on, or launchd runs it again; a
// stopped unit reads as not installed, or must be installed again to run.
func TestAMadeUpUnitIsStoppedKeptAndStartedAgainByTheSystemsOwnTool(t *testing.T) {
	t.Parallel()
	if !hasTool(here().goos) {
		p, run := livePlan(t)
		if err := Stop(t.Context(), p, run); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("Stop on %s gave %v, want ErrAbsent", here().goos, err)
		}
		return
	}
	p, run := runningPlan(t)
	if here().goos == "darwin" {
		p = launchdPlan(p.Name, filepath.Dir(p.Files[0].Path), "/bin/sleep", "600", true)
	}
	if err := Stop(t.Context(), p, run); err == nil {
		t.Error("Stop of a unit the system does not hold succeeded")
	}
	installed(t, p, run)
	if here().goos == "windows" {
		if err := Start(t.Context(), p, run); err != nil {
			t.Fatalf("Start: %v", err)
		}
		taskWhen(t, run, p.Name, "Start", true)
		for _, step := range []string{"Stop", "Stop again"} {
			if err := Stop(t.Context(), p, run); err != nil {
				t.Fatalf("%s: %v", step, err)
			}
			taskWhen(t, run, p.Name, step, false)
		}
		if st, err := Query(t.Context(), p, run); err != nil || !st.Installed || !st.Enabled {
			t.Errorf("after Stop Query reads %+v, %v; want installed and enabled", st, err)
		}
		if err := Start(t.Context(), p, run); err != nil {
			t.Fatalf("Start after Stop: %v", err)
		}
		taskWhen(t, run, p.Name, "Start after Stop", true)
		return
	}
	read := func(step string) Details {
		t.Helper()
		if here().goos == "darwin" {
			printWhen(t, run, p.Name, func(k map[string]string) bool { return k["state"] == "running" && k["pid"] != "" })
		}
		d, err := Detail(t.Context(), p, run)
		if err != nil || d.Phase != PhaseRunning || d.PID <= 0 {
			t.Fatalf("%s Detail reads %+v, %v; want PhaseRunning with a pid", step, d, err)
		}
		return d
	}
	first := read("after the install") // enable --now on Linux, RunAtLoad on macOS
	for _, step := range []string{"Stop", "Stop again"} {
		if err := Stop(t.Context(), p, run); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		goneWhen(t, run, first.PID, step)
	}
	// On macOS, Detail's PhaseStopped is the label booted out: a KeepAlive job whose program was
	// only ended reads running again or failed, with its last terminating signal.
	st, qerr := Query(t.Context(), p, run)
	d, derr := Detail(t.Context(), p, run)
	if qerr != nil || derr != nil || !st.Installed || !st.Enabled || st.Active || d.Phase != PhaseStopped || d.PID != 0 {
		t.Errorf("after Stop Query reads %+v (%v) and Detail %+v (%v); want installed, enabled, PhaseStopped and no pid", st, qerr, d, derr)
	}
	if b, err := os.ReadFile(p.Files[0].Path); err != nil || !bytes.Equal(b, p.Files[0].Bytes()) {
		t.Errorf("after Stop the unit's file %s holds %q (%v), want the plan's", p.Files[0].Path, b, err)
	}
	if err := Start(t.Context(), p, run); err != nil {
		t.Fatalf("Start after Stop: %v", err)
	}
	if again := read("after Start after Stop"); again.PID == first.PID {
		t.Errorf("Start after Stop reads the pid %d the stopped program had", again.PID)
	}
}
