package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// startEvents are the keys of a plist's top dict, other than RunAtLoad, KeepAlive and Sockets, by which
// launchd starts a job.
func startEvents() []string {
	return []string{"StartInterval", "StartCalendarInterval", "StartOnMount", "WatchPaths", "QueueDirectories", "MachServices", "LaunchEvents"}
}

// onDemand is whether the plan's files are of a service that a connection to its socket starts and
// nothing else, as Description.OnDemand renders it. It reads the files and no field of the plan, so a
// plan of Stored's and the Description's are one kind.
//
// On Linux it is a <stem>.service whose body has no [Install] section that names a target, beside its
// own <stem>.socket, whose body has one. On macOS it is a plist with Sockets and with neither RunAtLoad,
// nor KeepAlive, nor another key launchd starts a job by. A body that is empty or can't be read is not
// of the kind, and neither is a plan of Windows'.
func onDemand(goos string, p Plan) bool {
	switch goos {
	case "linux":
		stem, ok := strings.CutSuffix(p.Name, ".service")
		service := fileOf(p, p.Name).Body
		return ok && service != "" && len(installs(service)) == 0 && len(installs(fileOf(p, stem+".socket").Body)) > 0
	case "darwin":
		if len(p.Files) != 1 {
			return false
		}
		keys, err := plistKeys(p.Files[0].Body)
		if err != nil || keys["Sockets"] == "" {
			return false
		}
		for _, key := range append(startEvents(), "RunAtLoad", "KeepAlive") {
			if keys[key] != "" && keys[key] != "false" {
				return false
			}
		}
		return true
	}
	return false
}

// startedAtLogin is whether the file on disk that p's service file is to replace has systemd start the
// service at login or boot, where p, a plan of the kind onDemand, does not. A program that runs by such
// a file is to end, so that the service waits for a connection.
func startedAtLogin(t tool, p Plan) (bool, error) {
	if !t.onDemand {
		return false, nil
	}
	body, err := os.ReadFile(fileOf(p, p.Name).Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("the unit %s could not be read: %w", p.Name, err)
	}
	return len(installs(string(body))) > 0, nil
}

// endLogin stops what runs of the service that p, of the kind onDemand, takes the place of and that
// started at login or boot: each socket unit first, so no connection starts the old program again, and
// then the service, in any state but stopped or failed, as one that waits to be run again is.
func endLogin(ctx context.Context, t tool, p Plan, run Runner) error {
	for _, u := range append(slices.Clone(t.also), t) {
		props, err := propsOf(ctx, u, run)
		if err != nil {
			return err
		}
		if !runs(props) {
			continue
		}
		if err := must(ctx, run, u.stop); err != nil {
			return fmt.Errorf("%s started at login or boot and is to wait for a connection, and %s could not be stopped for it: %w", p.Name, unitOf(u), err)
		}
	}
	return nil
}

// loginEnded refuses, for Enable, which stops nothing, the plan p endLogin would stop something for.
// Written all the same, the file would tell the next Install nothing of the program that runs.
func loginEnded(ctx context.Context, t tool, p Plan, run Runner) error {
	was, err := startedAtLogin(t, p)
	if err != nil || !was {
		return err
	}
	props, err := propsOf(ctx, t, run)
	if err != nil {
		return err
	}
	if runs(props) {
		return refuse("%s runs as a service that starts at login or boot, and has to stop to wait for a connection: Install the plan, which stops it", p.Name)
	}
	return nil
}

// waiting is d, of a service of the kind onDemand on Linux, with the answer socket of its socket unit
// (systemctl show's properties). It is installed and enabled only when the socket unit is too. Where no
// program runs, it waits for a connection while systemd listens, whatever its last run ended by; a
// socket unit that failed, as the one of a service that was started too often does, listens no more, and
// its Result is the Reason; and one at rest was stopped.
func waiting(d Details, socket []byte) (Details, error) {
	st, err := readSystemd(socket, "enabled")
	if err != nil {
		return Details{}, err
	}
	props, err := parseSystemd(socket)
	if err != nil {
		return Details{}, err
	}
	d.Installed, d.Enabled = d.Installed && st.Installed, d.Enabled && st.Enabled
	if d.Phase != PhaseStopped && d.Phase != PhaseFailed {
		return d, nil
	}
	switch state := props["ActiveState"]; {
	case !st.Installed:
		d.Phase = PhaseUnknown
	case state == "active":
		d.Phase = PhaseWaiting
	case state == "inactive":
		d.Phase = PhaseStopped
	case state == "failed":
		d.Phase, d.Reason = PhaseFailed, props["Result"]
	default:
		d.Phase = PhaseUnknown
	}
	return d, nil
}

// waitingJob is d, of a service of the kind onDemand that launchd holds by the print out. launchd
// listens for it as long as it holds it, so where no program runs it waits for a connection, whatever
// its last run ended by. That is the Reason still, and where launchd prints no reason of a run that
// failed, the signal or the exit code it ended by.
func waitingJob(d Details, out []byte) Details {
	if d.Phase != PhaseStopped && d.Phase != PhaseFailed {
		return d
	}
	if keys := launchdKeys(out); d.Phase == PhaseFailed && d.Reason == "" {
		for _, key := range []string{"last terminating signal", "last exit code"} {
			if keys[key] != "" {
				d.Reason = key + " " + keys[key]
				break
			}
		}
	}
	d.Phase = PhaseWaiting
	return d
}
