package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Phase is whether a unit's program runs now, as Detail reads it.
type Phase int

// The phases Detail gives. PhaseUnknown is every answer that says none of the others: a unit the
// system does not hold, a Windows task, and a systemd unit between two states.
const (
	PhaseUnknown Phase = iota
	PhaseRunning
	PhaseStopped
	PhaseFailed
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

// endNotRunning is a second exit Restart takes from schtasks /end, for a task that is not running.
// windows-latest gave 0 for a task that never ran; its live row logs the exit for one that ran and
// was ended, from which this is set, or dropped where that is 0 too. A task /end does not hold is
// an error at the /run after it.
const endNotRunning = 1

// Start has the system's tool run the unit now: systemctl --user start on Linux, launchctl kickstart
// without -k on macOS, which runs the job when nothing runs and ends nothing, and schtasks /run on
// Windows. A unit the system does not hold is an error.
func Start(ctx context.Context, p Plan, run Runner) error {
	return start(ctx, here(), p, run)
}

// Restart has the system's tool end the unit's program and run it again: systemctl --user restart
// on Linux, and schtasks /end then /run on Windows, a task that was not running included. On macOS
// it is launchctl kickstart -k, then launchctl print, and when the print shows no pid, or a state
// other than running, one plain kickstart: code signing can refuse the first spawn after -k, and a
// plain kickstart then runs it, while on a job that runs it does nothing. A unit the system does not
// hold is an error.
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
// A unit the system does not hold is its State, PhaseUnknown and no error.
func Detail(ctx context.Context, p Plan, run Runner) (Details, error) {
	return detail(ctx, here(), p, run)
}

func start(ctx context.Context, h host, p Plan, run Runner) error {
	t, err := toolOf(h, p, run)
	if err != nil {
		return err
	}
	return must(ctx, run, t.start)
}

func restart(ctx context.Context, h host, p Plan, run Runner) error {
	t, err := toolOf(h, p, run)
	if err != nil {
		return err
	}
	switch h.goos {
	case "linux":
		return must(ctx, run, t.restart)
	case "windows":
		if _, _, err := ran(ctx, run, t.restart, endNotRunning); err != nil {
			return err
		}
		return must(ctx, run, t.start)
	}
	if err := must(ctx, run, t.restart); err != nil {
		return err
	}
	out, _, err := ran(ctx, run, t.query, 0)
	if err != nil {
		return err
	}
	if keys := launchdKeys(out); keys["pid"] != "" && keys["state"] == "running" {
		return nil
	}
	return must(ctx, run, t.start)
}

func detail(ctx context.Context, h host, p Plan, run Runner) (Details, error) {
	t, err := toolOf(h, p, run)
	if err != nil {
		return Details{}, err
	}
	switch h.goos {
	case "linux":
		out, _, err := ran(ctx, run, t.detail, 0)
		if err != nil {
			return Details{}, err
		}
		return readSystemdDetails(out)
	case "darwin":
		out, code, err := ran(ctx, run, t.query, 113) // a label the session does not hold
		if err != nil || code != 0 {
			return Details{}, err
		}
		return readLaunchd(out)
	}
	st, err := ask(ctx, h.goos, t, run)
	return Details{State: st}, err
}

// readSystemdDetails is the Details of systemctl show's properties. A unit systemd does not hold is
// its State alone.
func readSystemdDetails(out []byte) (Details, error) {
	st, err := readSystemd(out)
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

// readLaunchd is the Details of a print of a job launchd holds.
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
