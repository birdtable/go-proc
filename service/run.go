package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Phase is whether a unit's program runs now, as Detail reads it.
type Phase int

// The phases Detail gives. PhaseUnknown is every answer that says none of the others: a unit the
// system does not hold, a Windows task, and a systemd unit between two states. PhaseWaiting is given for
// a service that only its socket starts (Description.OnDemand) and for no other: no program of it runs,
// and the system listens and starts it on a connection. One that Stop took down is PhaseStopped.
const (
	PhaseUnknown Phase = iota
	PhaseRunning
	PhaseStopped
	PhaseFailed
	PhaseWaiting
)

// Details is what Detail reads about a unit: its State as Query gives it, whether its program runs,
// that program's pid (0 when none runs), the file the system loaded the unit from as the system
// gives it (launchd gives the path it resolved, /private/var for a plan's /var), and why its
// last run ended, for showing to a person only. Printed is true when Phase, PID, Path and Reason
// were read from text the tool prints for a person, as on macOS, where launchd gives no machine
// answer for them.
type Details struct {
	State
	Phase   Phase
	PID     int
	Path    string
	Reason  string
	Printed bool
}

// Start has the system's tool run the unit now: systemctl --user start on Linux, of the unit and
// each socket unit of the plan, launchctl kickstart without -k on macOS, which runs the job when
// nothing runs and ends nothing, and schtasks /run on Windows. On macOS a label launchd does not hold
// whose plist is on disk as the plan writes it, as Stop and Enable leave it, is bootstrapped from
// that plist first. A unit the system does not hold is an error, which on macOS names Install.
// Of a service that only its socket starts, Start runs the program now, with no connection, and after a
// Stop has the system listen again too. Install has it listen and runs nothing.
//
// After a Stop, Start does not wait for the Description's RestartDelay. On macOS 26.7.3 a user's agent
// with a delay of 20 seconds ran again within 0.1 seconds of Stop's return, whether it had run for 3
// seconds or for 25. A daemon was not looked at.
func Start(ctx context.Context, p Plan, run Runner) error {
	return start(ctx, here(), p, run)
}

// Stop has the system's tool end the unit's program and keep the unit installed, so Start runs it
// again with no Install: systemctl --user stop on Linux, of the unit and each socket unit of the
// plan, so nothing listens for it; launchctl bootout of the label on macOS, which keeps the plist on
// disk, since launchd runs again a KeepAlive job whose program is only ended; and schtasks /end on
// Windows. On Linux a timer's service, <stem>.service among the plan's files, is stopped with the
// timer, so a run in flight ends too. Query then reads the unit installed, and on macOS Detail reads
// PhaseStopped. A unit whose program does not run, a label Stop booted out included, is no error. A
// unit the system does not hold is the error Start gives for it: the tool's own exit, 5 from
// systemctl and 1 from schtasks, and on macOS launchctl print's 113, with no plist of the plan's on
// disk. Of Stored's plan of a socket unit whose service systemd does not have, Stop ends the socket
// alone, and that is no error; where systemd finds a file of that service and can't load it, Stop names
// both, and systemctl's exit can be an error though the socket ended. On macOS a label launchd holds
// whose plist on disk is not the plan's is an error that names Install, and nothing is booted out, as
// Start could not bootstrap that plist again; and one with no plist there, as Disable leaves it, is
// booted out, after which nothing of it is installed. After a bootout Stop waits until launchd holds the
// label no more, and is ErrStillHeld where it still does when the wait ends. A Start after it does not
// wait for the RestartDelay, as Start says. Stop removes the mark of a Move cut short, so the next Move
// does not start the unit. On Linux, when there is that mark, it stops the unit and then has systemd read
// the unit's file again, so Start runs the program of the file on disk; when the stop or that fails, it is
// an error and the mark stays.
func Stop(ctx context.Context, p Plan, run Runner) error {
	return stop(ctx, here(), p, run)
}

// Restart has the system's tool end the unit's program and run it again: systemctl --user restart
// on Linux, and schtasks /end then /run on Windows, where /end exits 0 for a task that is not
// running as for one that is (read on windows-latest), and a task it does not hold is an error. On macOS
// it is launchctl kickstart -k, then launchctl print, and when the print shows no pid, or a state
// other than running, one plain kickstart: code signing can refuse the first spawn after -k, and a
// plain kickstart then runs it, while on a job that runs it does nothing; a label Stop booted out is
// bootstrapped first, as Start does. A unit the system does not hold is an error. On Linux, when a Move
// was cut short, systemd first reads the unit's file again, and when that fails nothing is restarted.
// Of a service that only its socket starts, Restart runs the program now, with no connection, also where
// it only waited, and after a Stop has the system listen again too, as Start does.
//
// On macOS Restart waits for what is left of the Description's RestartDelay since the program's last
// start, so ctx is to last that long. On macOS 26.7.3 a user's agent with a delay of 20 seconds that had
// run for 3 was down for 17 more, and Restart returned after them; one that had run for 25 ran again
// within 0.2 seconds. Stop and then Start do not wait (Start). A daemon was not looked at.
func Restart(ctx context.Context, p Plan, run Runner) error {
	return restart(ctx, here(), p, run)
}

// Detail is what the system's tool says of the unit and its program. On Linux it reads systemctl
// show's properties: ActiveState active or reloading is PhaseRunning, inactive PhaseStopped and
// failed PhaseFailed, with MainPID, FragmentPath, and Result as the Reason when it is not success.
// On macOS it reads launchctl print's own keys (path, pid, state, last exit code, last terminating
// signal, last exit reason): a pid or a state of running is PhaseRunning, a last exit by a signal,
// an exit code other than 0 or a last exit reason is PhaseFailed, and any other state PhaseStopped;
// the Reason is the last exit reason as printed. On Windows it is Query's State and PhaseUnknown.
// A unit the system does not hold is its State, PhaseUnknown and no error; on macOS a label Stop
// booted out, or Enable wrote the plist of, is Query's State and PhaseStopped. Enabled is as Query
// reads it, launchd's list of disabled labels included.
//
// Of a service that only its socket starts (Description.OnDemand), whose program does not run,
// PhaseWaiting is that the system listens for it, whatever its last run ended by, which is still the
// Reason; on macOS that is the signal or exit code where launchd prints no reason. On Linux Detail reads
// the socket unit's properties too, and Installed and Enabled are only true when they are of both units: a
// socket unit that is inactive, as after Stop, is PhaseStopped, and one that failed is PhaseFailed with
// its Result as the Reason, as nothing listens until an Install or a Start.
func Detail(ctx context.Context, p Plan, run Runner) (Details, error) {
	return detail(ctx, here(), p, run)
}

func start(ctx context.Context, h host, p Plan, run Runner) error {
	t, err := toolOf(h, p, run, true)
	if err != nil {
		return err
	}
	if err := orParked(ctx, h.goos, t, p, run, t.start); err != nil {
		return err
	}
	return startedAnew(h.goos, p)
}

func stop(ctx context.Context, h host, p Plan, run Runner) error {
	t, err := toolOf(h, p, run, true)
	if err != nil {
		return err
	}
	if h.goos == "darwin" {
		if err := dropMark(p); err != nil {
			return err
		}
		out, code, err := ran(ctx, run, t.query, 113) // a label the session does not hold
		if err != nil {
			return err
		}
		ok, err := parked(p)
		there, terr := plistThere(p)
		switch {
		case err != nil || terr != nil:
			return errors.Join(err, terr)
		case code != 0 && ok:
			return nil // a label booted out with its plist kept is stopped already
		case code != 0:
			return notHeld(t.query, p, out) // not installed, the error Start gives
		case !ok && there:
			// Booted out, the label could not be bootstrapped again, so Start would fail.
			return fmt.Errorf("launchd holds %s, but the plist at %s is not the plan's, so nothing was booted out: Install the plan, which boots out a changed plist and bootstraps the plan's", p.Name, p.Files[0].Path)
		}
		return bootout(ctx, t, p.Name, t.halt, run)
	}
	halt, err := haltOf(ctx, t, p, run)
	if err != nil {
		return err
	}
	if err := must(ctx, run, halt); err != nil || h.goos != "linux" {
		return err
	}
	// The mark goes last: nothing else says that systemd may hold the file from before the Move.
	if err := reread(ctx, t, p, run); err != nil {
		return err
	}
	return dropMark(p)
}

// haltOf is t.halt, and for Stored's plan of a socket unit alone without a service that is not loaded:
// given that one too, systemctl stops the socket and exits 5 all the same.
func haltOf(ctx context.Context, t tool, p Plan, run Runner) ([]string, error) {
	if len(t.also) == 0 || fileOf(p, p.Name).Body != "" {
		return t.halt, nil
	}
	props, err := propsOf(ctx, t, run)
	if err != nil {
		return nil, err
	}
	if props["LoadState"] == "not-found" && !runs(props) {
		return slices.DeleteFunc(t.halt, func(arg string) bool { return arg == p.Name }), nil
	}
	return t.halt, nil
}

// notHeld is the error of argv, which exited 113 as launchd holds no label p.Name, where no plist of
// the plan's is on disk: a unit that is not installed, to Start, Restart and Stop alike, as one is
// after Disable once it has stopped.
func notHeld(argv []string, p Plan, out []byte) error {
	return fmt.Errorf("%s exited 113, as launchd holds no %s and no plist of the plan's is on disk: %s; Install the plan to have it run", strings.Join(argv, " "), p.Name, bytes.TrimSpace(out))
}

// orParked is must of argv, except that on macOS, where launchctl exits 113 for a label its domain
// does not hold, a label Stop booted out, whose plist is on disk as the plan writes it (parked), is
// bootstrapped from that plist and argv run once more. Any other label launchd does not hold is an
// error.
func orParked(ctx context.Context, goos string, t tool, p Plan, run Runner, argv []string) error {
	if goos != "darwin" {
		return must(ctx, run, argv)
	}
	out, code, err := ran(ctx, run, argv, 113)
	if err != nil || code == 0 {
		return err
	}
	ok, err := parked(p)
	if err != nil {
		return err
	}
	if !ok {
		return notHeld(argv, p, out)
	}
	return mustAll(ctx, run, t.install, argv)
}

func restart(ctx context.Context, h host, p Plan, run Runner) error {
	t, err := toolOf(h, p, run, true)
	if err != nil {
		return err
	}
	switch h.goos {
	case "linux":
		if err := reread(ctx, t, p, run); err != nil {
			return err
		}
		if err := must(ctx, run, t.restart); err != nil {
			return err
		}
		return dropMark(p)
	case "windows":
		if err := must(ctx, run, t.restart); err != nil {
			return err
		}
		return must(ctx, run, t.start)
	}
	if err := orParked(ctx, h.goos, t, p, run, t.restart); err != nil {
		return err
	}
	out, _, err := ran(ctx, run, t.query, 0)
	if err != nil {
		return err
	}
	if keys := launchdKeys(out); keys["pid"] != "" && keys["state"] == "running" {
		return dropMark(p)
	}
	if err := must(ctx, run, t.start); err != nil {
		return err
	}
	return dropMark(p)
}

func detail(ctx context.Context, h host, p Plan, run Runner) (Details, error) {
	t, err := toolOf(h, p, run, false)
	if err != nil {
		return Details{}, err
	}
	switch h.goos {
	case "linux":
		out, _, err := ran(ctx, run, t.detail, 0)
		if err != nil {
			return Details{}, err
		}
		d, err := readSystemdDetails(out, t.enabledAs())
		if err != nil || !t.onDemand {
			return d, err
		}
		if out, _, err = ran(ctx, run, t.also[0].detail, 0); err != nil {
			return Details{}, err
		}
		return waiting(d, out)
	case "darwin":
		out, code, err := ran(ctx, run, t.query, 113) // a label the session does not hold
		if err != nil {
			return Details{}, err
		}
		if code != 0 {
			ok, err := parked(p)
			if err != nil || !ok {
				return Details{}, err
			}
			listed, err := onDisabledList(ctx, t, p, run)
			if err != nil {
				return Details{}, err
			}
			return Details{Installed: true, Enabled: !listed, Phase: PhaseStopped}, nil
		}
		d, err := readLaunchd(out)
		if err != nil {
			return Details{}, err
		}
		if t.onDemand {
			d = waitingJob(d, out)
		}
		if d.Enabled, err = plistThere(p); err != nil || !d.Enabled {
			return d, err
		}
		listed, err := onDisabledList(ctx, t, p, run)
		if err != nil {
			return Details{}, err
		}
		d.Enabled = !listed
		return d, nil
	}
	st, err := ask(ctx, h.goos, t, run)
	return Details{State: st}, err
}

// readSystemdDetails is the Details of systemctl show's properties, enabled as readSystemd has it. A
// unit systemd does not hold is its State alone.
func readSystemdDetails(out []byte, enabledAs string) (Details, error) {
	st, err := readSystemd(out, enabledAs)
	if err != nil || !st.Installed {
		return Details{State: st}, err
	}
	props, err := parseSystemd(out)
	if err != nil {
		return Details{}, err
	}
	d := Details{State: st, Path: props["FragmentPath"]}
	if pid := props["MainPID"]; pid != "" {
		if d.PID, err = strconv.Atoi(pid); err != nil || d.PID < 0 {
			return Details{}, fmt.Errorf("systemctl show gave a MainPID that is no process id: %q", pid)
		}
	}
	if r := props["Result"]; r != "success" {
		d.Reason = r
	}
	switch props["ActiveState"] {
	case "active", "reloading":
		d.Phase = PhaseRunning
	case "inactive":
		d.Phase = PhaseStopped
	case "failed":
		d.Phase = PhaseFailed
	}
	return d, nil
}

// launchdKeys is launchctl print's keys of the job itself, one tab in, each with the first value
// printed for it, as key = value cut at its first '='; a nested block's keys are deeper, and are
// left out.
func launchdKeys(out []byte) map[string]string {
	keys := map[string]string{}
	for line := range strings.Lines(string(out)) {
		if len(line) < 2 || line[0] != '\t' || line[1] == '\t' {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			k = strings.TrimSpace(k)
			if _, seen := keys[k]; !seen {
				keys[k] = strings.TrimSpace(v)
			}
		}
	}
	return keys
}

// readLaunchd is the Details of a print of a job launchd holds, enabled as ask has it.
func readLaunchd(out []byte) (Details, error) {
	keys := launchdKeys(out)
	d := Details{Installed: true, Enabled: true, Path: keys["path"], Reason: keys["last exit reason"], Printed: true}
	if pid, ok := keys["pid"]; ok {
		var err error
		if d.PID, err = strconv.Atoi(pid); err != nil || d.PID <= 0 {
			return Details{}, fmt.Errorf("launchctl print gave a pid that is no process id: %q", pid)
		}
	}
	code, _, _ := strings.Cut(keys["last exit code"], ":")
	exited, err := strconv.Atoi(code)
	switch state, ok := keys["state"]; {
	case d.PID != 0 || state == "running":
		d.Phase = PhaseRunning
	case !ok:
	case d.Reason != "" || keys["last terminating signal"] != "" || err == nil && exited != 0:
		d.Phase = PhaseFailed
	default:
		d.Phase = PhaseStopped
	}
	return d, nil
}
