//go:build live && unix

package service

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/birdtable/go-testkit"
)

// demandRig is a made-up service of activated with a path socket, on demand or at login, in the user's
// scope of this system's own tool.
type demandRig struct {
	h             host
	run           Runner
	name, log     string
	sock          string
	demand, login Plan
}

// newDemandRig is a demandRig whose program has the second argument mode, when it is not empty. Nothing
// is installed yet, and it is removed after the test whatever the test found. It skips the test, with
// the reason, where there is no user manager on Linux or no login session on macOS.
func newDemandRig(t *testing.T, mode string) demandRig {
	t.Helper()
	dir := testkit.ShortDir(t)
	r := demandRig{h: here(), run: realTool(), log: filepath.Join(dir, "log"), sock: filepath.Join(dir, "1.sock")}
	uid := strconv.Itoa(os.Getuid())
	switch r.h.goos {
	case "linux":
		r.name, r.run = "app-"+liveID(t), realTool("XDG_RUNTIME_DIR=/run/user/"+uid)
		// The runtime folder of the user's manager is on its search path; the config folder under the
		// test's own home is not.
		r.h.folders = r.h.folders[1:]
		if out, code, err := r.run(t.Context(), []string{"systemctl", "--user", "show-environment"}); code != 0 || err != nil {
			t.Skipf("this system has no user manager for systemctl --user to reach (exit %d, %v): %s", code, err, bytes.TrimSpace(out))
		}
	case "darwin":
		r.name = "com.example.app." + liveID(t)
		if _, code, err := r.run(t.Context(), []string{"launchctl", "print", "gui/" + uid}); code != 0 || err != nil {
			t.Skipf("this system has no login session gui/%s for launchctl to bootstrap into (exit %d, %v)", uid, code, err)
		}
	default:
		t.Skipf("%s has no service that a socket starts", r.h.goos)
	}
	d := Description{Name: r.name, Argv: []string{activated(t, dir), r.name}, Log: r.log, Sockets: []string{r.sock}}
	if mode != "" {
		d.Argv = append(d.Argv, mode)
	}
	r.login = planned(t, r.h, d)
	d.OnDemand = true
	r.demand = planned(t, r.h, d)
	t.Cleanup(func() {
		if err := Remove(context.WithoutCancel(t.Context()), r.demand, r.run); err != nil {
			t.Errorf("the made-up service %s could not be removed after the test: %v", r.name, err)
		}
	})
	return r
}

// does fails the test when the call named step does.
func (r demandRig) does(t *testing.T, step string, call func(context.Context, Plan, Runner) error, p Plan) {
	t.Helper()
	if err := call(t.Context(), p, r.run); err != nil {
		t.Fatalf("%s: %v\n%s", step, err, logOf(r.log))
	}
}

// starts is how often the program ran so far, by the lines it wrote to its log.
func (r demandRig) starts(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(r.log)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	n := 0
	for line := range strings.Lines(string(b)) {
		if line == "started\n" {
			n++
		}
	}
	return n
}

// ran fails the test unless the program ran want times so far.
func (r demandRig) ran(t *testing.T, step string, want int) {
	t.Helper()
	if got := r.starts(t); got != want {
		t.Fatalf("after %s the program ran %d times so far, want %d\n%s", step, got, want, logOf(r.log))
	}
}

// startedTimes waits up to 60 seconds, every 100ms, for the program to have run want times or more: one
// the system calls running may not have written its line yet.
func (r demandRig) startedTimes(t *testing.T, step string, want int) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for r.starts(t) < want {
		if time.Now().After(deadline) {
			t.Fatalf("after %s the program did not run %d times in 60 seconds\n%s", step, want, logOf(r.log))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// reads waits up to 60 seconds, every 100ms, for Detail of p to read the phase want, and gives that
// Details. It fails the test with the last one read otherwise.
func (r demandRig) reads(t *testing.T, step string, p Plan, want Phase) Details {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		d, err := Detail(t.Context(), p, r.run)
		if err != nil {
			t.Fatalf("after %s Detail: %v", step, err)
		}
		if d.Phase == want {
			return d
		}
		if time.Now().After(deadline) {
			t.Fatalf("after %s Detail reads %+v for 60 seconds, want the phase %d\n%s", step, d, want, logOf(r.log))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// waits fails the test unless the service on demand waits: Detail reads PhaseWaiting with no pid, Query
// reads it installed and enabled, both read the same by the plan Stored gives of it, and no login starts
// its program (atLogin).
func (r demandRig) waits(t *testing.T, step string) Details {
	t.Helper()
	d := r.reads(t, step, r.demand, PhaseWaiting)
	st, err := Query(t.Context(), r.demand, r.run)
	if err != nil || !st.Installed || !st.Enabled || st.Active || d.State != st || d.PID != 0 {
		t.Errorf("after %s Query reads %+v, %v and Detail %+v; want the same state, installed, enabled and not active, and no pid", step, st, err, d)
	}
	s, err := stored(r.h, r.name, User)
	if err != nil {
		t.Fatalf("after %s Stored(%q): %v", step, r.name, err)
	}
	sst, err := Query(t.Context(), s, r.run)
	sd, derr := Detail(t.Context(), s, r.run)
	if err != nil || derr != nil || sst != st || sd != d {
		t.Errorf("after %s Stored's plan reads %+v, %v and %+v, %v; want %+v and %+v as the Description's", step, sst, err, sd, derr, st, d)
	}
	r.atLogin(t, step, false, true)
	return d
}

// atLogin fails the test unless a login starts the program only as program says, and has the system
// listen only as listens says: on Linux by the targets that want each unit, which the enable links make,
// and systemctl is-enabled, and on macOS by the plist on disk.
func (r demandRig) atLogin(t *testing.T, step string, program, listens bool) {
	t.Helper()
	if r.h.goos == "darwin" {
		b, err := os.ReadFile(r.demand.Files[0].Path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		if there, runs := err == nil, bytes.Contains(b, []byte("RunAtLoad")) || bytes.Contains(b, []byte("KeepAlive")); there != listens || runs != program {
			t.Errorf("after %s the plist is there: %t, and runs the program at load: %t; want %t and %t", step, there, runs, listens, program)
		}
		return
	}
	for _, u := range []struct {
		unit, target string
		want         bool
	}{{r.name + ".service", "default.target", program}, {r.name + ".socket", "sockets.target", listens}} {
		out, code, err := r.run(t.Context(), []string{"systemctl", "--user", "show", "-p", "WantedBy", "--value", u.unit})
		if err != nil || code != 0 || bytes.Contains(out, []byte(u.target)) != u.want {
			t.Errorf("after %s systemd has %s wanted by %q (exit %d, %v), want %s among them: %t", step, u.unit, out, code, err, u.target, u.want)
		}
		out, _, err = r.run(t.Context(), []string{"systemctl", "--user", "is-enabled", u.unit}) // it exits 1 for disabled
		if answer := string(bytes.TrimSpace(out)); err != nil || (answer == "enabled") != u.want {
			t.Errorf("after %s systemd answers %q (%v) for %s, want enabled: %t", step, answer, err, u.unit, u.want)
		}
	}
}

// refused fails the test when a connection to the service's socket is taken.
func (r demandRig) refused(t *testing.T, step string) {
	t.Helper()
	var d net.Dialer
	if c, err := d.DialContext(t.Context(), "unix", r.sock); err == nil {
		_ = c.Close()
		t.Errorf("after %s a connection to %s was taken; want it refused", step, r.sock)
	}
}

// TestALiveServiceOnDemandRunsOnAConnectionAndWaitsAgain: built with -tags live, on systemd's user
// manager and in launchd's login session, a made-up service on demand, whose program answers one
// connection and exits 0, is installed: no program runs, and it waits. A connection starts the program
// and is answered, and when it has ended the service waits again, and the next connection does the same.
// An Install of the same plan runs nothing. After Stop a connection is refused and Detail reads
// PhaseStopped, and Install has it wait again with no program run. Start after a Stop runs the program
// with no connection, and it waits once that has ended. Each time it waits, Stored's plan reads the same
// Query and Detail as the Description's. Windows is not built.
//
// What it costs when this fails: the program runs from the login on though nobody asks anything of it,
// or a connection is never answered, the first or the one after the program's end.
func TestALiveServiceOnDemandRunsOnAConnectionAndWaitsAgain(t *testing.T) {
	t.Parallel()
	r := newDemandRig(t, "once")
	r.does(t, "Install", Install, r.demand)
	r.waits(t, "Install")
	r.ran(t, "Install", 0)
	for i, step := range []string{"the first connection", "the second connection"} {
		listening(t, step, r.sock, r.name, r.log)
		r.waits(t, step)
		r.ran(t, step, i+1)
	}
	r.does(t, "Install again", Install, r.demand)
	r.waits(t, "Install again")
	r.ran(t, "Install again", 2)

	r.does(t, "Stop", Stop, r.demand)
	r.refused(t, "Stop")
	r.reads(t, "Stop", r.demand, PhaseStopped)
	r.does(t, "Install after Stop", Install, r.demand)
	r.waits(t, "Install after Stop")
	r.ran(t, "Install after Stop", 2)
	listening(t, "Install after Stop", r.sock, r.name, r.log)
	r.waits(t, "the third connection")
	r.ran(t, "the third connection", 3)

	r.does(t, "Stop again", Stop, r.demand)
	r.does(t, "Start after Stop", Start, r.demand)
	if d := r.reads(t, "Start after Stop", r.demand, PhaseRunning); d.PID <= 0 {
		t.Errorf("after Start Detail reads %+v, want a pid", d)
	}
	listening(t, "Start after Stop", r.sock, r.name, r.log)
	r.waits(t, "the end of the program Start ran")
	r.ran(t, "the end of the program Start ran", 4)
}

// TestALiveServiceOnDemandRestartedRunsNowAndListens: built with -tags live, on systemd's user manager
// and in launchd's login session, a made-up service on demand, whose program answers one connection and
// exits 0, is restarted while it waits, and again after a Stop: each time the program runs with no
// connection, the next connection is answered by that run, and once it has ended the service waits.
// Restarted while it runs, the program is another process. Windows is not built.
//
// What it costs when this fails: a Restart leaves the service as it was, or its program runs with
// nothing listening for it.
func TestALiveServiceOnDemandRestartedRunsNowAndListens(t *testing.T) {
	t.Parallel()
	r := newDemandRig(t, "once")
	r.does(t, "Install", Install, r.demand)
	r.waits(t, "Install")
	r.does(t, "Restart while it waits", Restart, r.demand)
	old := r.reads(t, "Restart while it waits", r.demand, PhaseRunning).PID
	r.startedTimes(t, "Restart while it waits", 1)
	r.does(t, "Restart while it runs", Restart, r.demand)
	goneWhen(t, r.run, old, "Restart while it runs")
	r.reads(t, "Restart while it runs", r.demand, PhaseRunning)
	r.startedTimes(t, "Restart while it runs", 2)
	listening(t, "Restart while it runs", r.sock, r.name, r.log)
	r.waits(t, "the end of the program Restart ran")
	r.ran(t, "the end of the program Restart ran", 2)

	r.does(t, "Stop", Stop, r.demand)
	r.refused(t, "Stop")
	r.does(t, "Restart after Stop", Restart, r.demand)
	r.reads(t, "Restart after Stop", r.demand, PhaseRunning)
	listening(t, "Restart after Stop", r.sock, r.name, r.log)
	r.waits(t, "the end of the program Restart ran after Stop")
	r.ran(t, "the end of the program Restart ran after Stop", 3)
}

// TestALiveServiceAtLoginBecomesOneOnDemandAndBack: built with -tags live, on systemd's user manager and
// in launchd's login session, a made-up service at login with a socket runs. Installed on demand over it
// the program ends, nothing starts it at login, on Linux with no enable link of its service left, and it
// waits; a connection is answered by a new run. Installed at login again it is started at login, and its
// program runs. Stopped, and then installed on demand, it waits with no program run; stopped again, and
// installed at login, it runs. Windows is not built.
//
// What it costs when this fails: a person who sets a service to run on demand finds it running after
// each login as before, or the old program answers.
func TestALiveServiceAtLoginBecomesOneOnDemandAndBack(t *testing.T) {
	t.Parallel()
	r := newDemandRig(t, "")
	r.does(t, "Install at login", Install, r.login)
	listening(t, "Install at login", r.sock, r.name, r.log)
	r.atLogin(t, "Install at login", true, true)
	old := r.reads(t, "Install at login", r.login, PhaseRunning).PID

	r.does(t, "Install on demand while it runs", Install, r.demand)
	goneWhen(t, r.run, old, "Install on demand while it runs")
	r.waits(t, "Install on demand while it runs")
	r.ran(t, "Install on demand while it runs", 1)
	listening(t, "Install on demand while it runs", r.sock, r.name, r.log)
	r.ran(t, "a connection", 2)

	r.does(t, "Install at login again", Install, r.login)
	r.reads(t, "Install at login again", r.login, PhaseRunning)
	r.atLogin(t, "Install at login again", true, true)
	listening(t, "Install at login again", r.sock, r.name, r.log)

	r.does(t, "Stop", Stop, r.login)
	before := r.starts(t)
	r.does(t, "Install on demand after Stop", Install, r.demand)
	r.waits(t, "Install on demand after Stop")
	r.ran(t, "Install on demand after Stop", before)
	r.does(t, "Stop on demand", Stop, r.demand)
	r.does(t, "Install at login after Stop", Install, r.login)
	r.reads(t, "Install at login after Stop", r.login, PhaseRunning)
	r.atLogin(t, "Install at login after Stop", true, true)
	listening(t, "Install at login after Stop", r.sock, r.name, r.log)
	r.ran(t, "Install at login after Stop", before+1)
}

// TestALiveServiceOnDemandTurnedOffIsStartedByNothing: built with -tags live, on systemd's user manager
// and in launchd's login session, a made-up service on demand whose program a connection started is
// turned off by Disable and then Stop, and another by Stop and then Disable. After Disable alone a
// connection is answered still; after both its program has ended, a connection is refused and starts
// nothing, no enable link of its socket unit or service is left on Linux, and no plist and no held label
// on macOS. Enable then sets it for the next login with nothing listening, and Install has it wait with no
// program run, and a connection is answered. Windows is not built.
//
// What it costs when this fails: a person turns a service off, and the next connection, or the first
// one after the next login, starts it again.
func TestALiveServiceOnDemandTurnedOffIsStartedByNothing(t *testing.T) {
	t.Parallel()
	for _, disableFirst := range []bool{true, false} {
		both := "Stop and then Disable"
		if disableFirst {
			both = "Disable and then Stop"
		}
		t.Run(both, func(t *testing.T) {
			t.Parallel()
			r := newDemandRig(t, "")
			r.does(t, "Install", Install, r.demand)
			listening(t, "Install", r.sock, r.name, r.log)
			pid := r.reads(t, "a connection", r.demand, PhaseRunning).PID
			if disableFirst {
				r.does(t, "Disable", Disable, r.demand)
				r.atLogin(t, "Disable", false, false)
				listening(t, "Disable", r.sock, r.name, r.log)
				r.does(t, "Stop after Disable", Stop, r.demand)
			} else {
				r.does(t, "Stop", Stop, r.demand)
				r.refused(t, "Stop")
				r.atLogin(t, "Stop", false, true)
				r.does(t, "Disable after Stop", Disable, r.demand)
			}
			goneWhen(t, r.run, pid, both)
			r.refused(t, both)
			r.atLogin(t, both, false, false)
			if st, err := Query(t.Context(), r.demand, r.run); err != nil || st.Enabled || st.Active || st.Installed != (r.h.goos == "linux") {
				t.Errorf("after %s Query reads %+v, %v; want it not enabled and not active, and installed on Linux alone", both, st, err)
			}
			if r.h.goos == "darwin" {
				if _, code, err := r.run(t.Context(), []string{"launchctl", "print", "gui/" + strconv.Itoa(os.Getuid()) + "/" + r.name}); err != nil || code != 113 {
					t.Errorf("after %s launchctl print of the label exits %d (%v), want 113", both, code, err)
				}
			}
			r.ran(t, both, 1)

			r.does(t, "Enable", Enable, r.demand)
			r.atLogin(t, "Enable", false, true)
			r.refused(t, "Enable")
			r.does(t, "Install after it was off", Install, r.demand)
			r.waits(t, "Install after it was off")
			r.ran(t, "Install after it was off", 1)
			listening(t, "Install after it was off", r.sock, r.name, r.log)
		})
	}
}

// TestALiveServiceOnDemandStoppedWhileConnectionsComeInStaysDown: built with -tags live, on systemd's
// user manager and in launchd's login session, a made-up service on demand runs a program that takes no
// connection, so the one that started it waits unanswered, and more come in all the while. Stop ends the
// program, a connection is refused, Detail reads PhaseStopped, and the program did not run again; so
// three times, with an Install between. Windows is not built.
//
// What it costs when this fails: a stopped service runs on, started by a connection that was waiting
// when its program ended.
func TestALiveServiceOnDemandStoppedWhileConnectionsComeInStaysDown(t *testing.T) {
	t.Parallel()
	r := newDemandRig(t, "hold")
	for round := 1; round <= 3; round++ {
		r.does(t, "Install", Install, r.demand)
		var dial net.Dialer
		first, err := dial.DialContext(t.Context(), "unix", r.sock)
		if err != nil {
			t.Fatalf("round %d: the first connection: %v", round, err)
		}
		pid := r.reads(t, "the first connection", r.demand, PhaseRunning).PID
		r.startedTimes(t, "the first connection", round)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			for ctx.Err() == nil {
				within, end := context.WithTimeout(ctx, 100*time.Millisecond) // a full backlog takes no more
				if c, err := dial.DialContext(within, "unix", r.sock); err == nil {
					_ = c.Close()
				}
				end()
			}
		}()
		err = Stop(t.Context(), r.demand, r.run)
		cancel()
		<-done
		_ = first.Close()
		if err != nil {
			t.Fatalf("round %d: Stop: %v\n%s", round, err, logOf(r.log))
		}
		goneWhen(t, r.run, pid, "Stop")
		r.refused(t, "Stop")
		r.reads(t, "Stop", r.demand, PhaseStopped)
		r.ran(t, "Stop", round)
	}
}

// TestALiveServiceOnDemandWhoseProgramEndsAtOnceReadsSo: built with -tags live, on systemd's user
// manager and in launchd's login session, a made-up service on demand has a program that exits 3 at once
// and takes no connection. On Linux one connection has systemd start it until its start limit, and then
// the socket unit fails: Detail reads PhaseFailed with the Reason service-start-limit-hit, and a
// connection is refused; once the limit's 10 seconds have passed, Install has it wait again with no
// program run. On macOS launchd starts it again for the connection that waits, and goes on
// listening: Detail reads PhaseWaiting with the Reason last exit code 3. Windows is not built.
//
// What it costs when this fails: a program that can't serve reads as a service that waits, and nobody is
// told why no connection is answered.
func TestALiveServiceOnDemandWhoseProgramEndsAtOnceReadsSo(t *testing.T) {
	t.Parallel()
	r := newDemandRig(t, "quit")
	r.does(t, "Install", Install, r.demand)
	r.waits(t, "Install")
	var dial net.Dialer
	c, err := dial.DialContext(t.Context(), "unix", r.sock)
	if err != nil {
		t.Fatalf("the connection: %v", err)
	}
	defer c.Close()
	if r.h.goos == "linux" {
		d := r.reads(t, "a connection", r.demand, PhaseFailed)
		if d.Reason != "service-start-limit-hit" {
			t.Errorf("Detail reads %+v, want the Reason service-start-limit-hit", d)
		}
		r.refused(t, "the start limit")
		ran := r.starts(t)
		t.Logf("systemd ran the program %d times and then failed its socket unit: %+v", ran, d)
		_ = c.Close()
		time.Sleep(11 * time.Second) // systemd's DefaultStartLimitIntervalSec is 10 seconds
		r.does(t, "Install after the start limit", Install, r.demand)
		r.waits(t, "Install after the start limit")
		r.ran(t, "Install after the start limit", ran)
		return
	}
	r.startedTimes(t, "the connection that waits", 2)
	d := r.waits(t, "the program's second end")
	if d.Reason != "last exit code 3" {
		t.Errorf("Detail reads %+v, want the Reason last exit code 3", d)
	}
	t.Logf("launchd ran the program %d times so far and holds the service: %+v", r.starts(t), d)
}
