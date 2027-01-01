package service

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Enable sets the unit to start when the user logs in, or for a System plan when the computer boots,
// and starts and stops nothing: what runs goes on, and what does not run waits for that login, or
// for Start. It writes the plan's files, as Install does, so a plan that was never installed is
// installed by it, and then asks the tool and returns an error unless the unit is installed and
// enabled. On Linux it is systemctl's enable of the unit and each socket unit of the plan with no
// --now, so nothing listens on a socket yet; on macOS the plist is written where launchd takes it at
// the next login, and nothing is bootstrapped; and on Windows the task is created again from the
// plan's XML with each of its triggers on, which ends no run of it.
//
// A plan that names nothing to start it at login is refused as ErrNoLogin. A changed plan that only
// Install can take, as something that runs is to be stopped for it, is refused as ErrUsage once the
// tool has answered that it runs, and before anything is written: on macOS a label launchd holds
// whose plist on disk is not the plan's, and on Linux a socket unit that is new, changed or no
// longer named by the plan while it or its service runs. On macOS a label disabled on launchd's own
// list is refused as ErrOnDisabledList, before anything is written, and the list is left as it is.
//
// A service that only its socket starts (Description.OnDemand) is set to have its socket listened on
// from the next login or boot, and is itself no more started there than Install has it: on Linux
// Enable disables the service and enables its socket unit. In the place of the same service as it
// starts at login, while that runs, it is the ErrUsage of a plan only Install can take.
func Enable(ctx context.Context, p Plan, run Runner) error {
	return enable(ctx, here(), p, run)
}

// Disable sets the unit not to start at login, or for a System plan at boot, and starts and stops
// nothing: what runs goes on, and Stop ends it as before. A plan that is not installed is no error,
// and nothing is written for it. The tool is asked afterwards, and a unit it still answers is
// enabled is an error. On Linux it is systemctl's disable of the unit and each socket unit of the
// plan, and of a socket unit <stem>.socket an earlier plan of <stem>.service left, which would start
// the service at the next login; the files stay. On Windows the task is created again from the
// plan's XML with each of its triggers off, so Start still runs it, and a plan whose XML has no
// trigger at login or boot is refused as ErrNoLogin. Of a service that only its socket starts, nothing
// listens on the socket from the next login on, while it listens until Stop: Disable and then Stop leave
// nothing that starts it.
//
// On macOS the plist is removed, as launchd takes at login each one it finds. So a unit that runs is
// held by launchd until it is stopped or the user logs out, and then nothing of it is installed:
// Query says so, and Start is an error that names Install. A unit that is stopped when Disable is
// called ends there too. For a unit that runs and does not start at login, Install it and then call
// Disable. Disable removes the mark of a Move cut short, as Stop does.
func Disable(ctx context.Context, p Plan, run Runner) error {
	return disable(ctx, here(), p, run)
}

func enable(ctx context.Context, h host, p Plan, run Runner) error {
	t, err := toolOf(h, p, run, true)
	if err != nil {
		return err
	}
	if err := p.hasBody(); err != nil {
		return err
	}
	if err := socketFree(p.Socket); err != nil {
		return err
	}
	var orphan *tool
	switch h.goos {
	case "windows":
		var on Plan
		if on, err = triggered(p, true); err == nil {
			err = createTask(ctx, h, on, run)
		}
	case "darwin":
		err = enablePlist(ctx, t, p, run)
	default:
		orphan, err = enableUnits(ctx, h, t, p, run)
	}
	if err != nil {
		return err
	}
	now, err := statesOf(ctx, h.goos, t, p, run)
	if err != nil {
		return err
	}
	if err := confirm(t, p, now, false); err != nil {
		return err
	}
	return orphanGone(ctx, t, orphan, run)
}

func disable(ctx context.Context, h host, p Plan, run Runner) error {
	t, err := toolOf(h, p, run, true)
	if err != nil {
		return err
	}
	if err := dropMark(p); err != nil {
		return err
	}
	switch h.goos {
	case "windows":
		if err := p.hasBody(); err != nil {
			return err
		}
		off, err := triggered(p, false)
		if err != nil {
			return err
		}
		if st, err := ask(ctx, h.goos, t, run); err != nil || !st.Installed {
			return err
		}
		if err := createTask(ctx, h, off, run); err != nil {
			return err
		}
	case "darwin":
		if err := disablePlist(p); err != nil {
			return err
		}
	default:
		return disableUnits(ctx, t, run)
	}
	now, err := statesOf(ctx, h.goos, t, p, run)
	if err != nil {
		return err
	}
	if now[0].Enabled {
		return stillEnabled(t, p.Name)
	}
	return nil
}

// stillEnabled is the error of a unit Disable disabled and the tool then answers is enabled.
func stillEnabled(t tool, unit string) error {
	return fmt.Errorf("%s still answers that %s is enabled, after it was disabled", t.query[0], unit)
}

// enableUnits writes the plan's files and has systemctl enable its units, starting none. It gives the
// socket unit it dropped (dropOrphan), nil when there was none.
func enableUnits(ctx context.Context, h host, t tool, p Plan, run Runner) (*tool, error) {
	units := append([]tool{t}, t.also...)
	if t.onDemand {
		units = t.also // the service's file has no such section, as only its socket starts it
	}
	for _, u := range units {
		// A unit whose file the plan does not hold is systemd's to judge.
		if f := fileOf(p, unitOf(u)); f.Path != "" && len(installs(f.Body)) == 0 {
			return nil, refuseLogin("the unit file %s has no [Install] section that names a target, so systemd has nothing to start it by", f.Path)
		}
	}
	if err := loginEnded(ctx, t, p, run); err != nil {
		return nil, err
	}
	if err := socketsAtRest(ctx, t, p, run); err != nil {
		return nil, err
	}
	if err := makeLog(p.Log); err != nil {
		return nil, err
	}
	orphan, err := dropOrphan(ctx, h, t, run)
	if err != nil {
		return nil, err
	}
	if _, err := write(p.Files); err != nil {
		return nil, err
	}
	return orphan, mustAll(ctx, run, t.reload, t.off, t.enable)
}

// socketsAtRest refuses a plan whose new files need something stopped first, as Install stops it
// (restage, dropOrphan): one with a socket unit that is new, whose file differs, or that an earlier
// plan left, while that socket unit or the plan's unit runs. Written with nothing stopped, the files
// would read as unchanged to the next Install, and the old socket would stay for good.
func socketsAtRest(ctx context.Context, t tool, p Plan, run Runner) error {
	var changed []tool
	left, err := orphanFiles(t)
	if err != nil {
		return err
	}
	if len(left) > 0 {
		changed = append(changed, *t.orphan)
	}
	for _, u := range t.also {
		f := fileOf(p, unitOf(u))
		have, err := os.ReadFile(f.Path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("the socket unit %s could not be read: %w", f.Path, err)
		}
		if err != nil || !bytes.Equal(have, f.Bytes()) {
			changed = append(changed, u)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	for _, u := range append(slices.Clone(changed), t) {
		props, err := propsOf(ctx, u, run)
		if err != nil {
			return err
		}
		if runs(props) {
			return refuse("the socket unit %s is new, changed or no longer in the plan, and %s runs, which has to stop for it: Install the plan, which stops it and starts it again", unitOf(changed[0]), unitOf(u))
		}
	}
	return nil
}

// disableUnits has systemctl disable, in one command, each of the plan's units systemd knows, and the
// socket unit an earlier plan left when a file of it is there (tool.orphan), and stops none. It goes
// by systemd's properties as they are, since a unit whose file systemd refused can still be enabled.
func disableUnits(ctx context.Context, t tool, run Runner) error {
	units := append([]tool{t}, t.also...)
	left, err := orphanFiles(t)
	if err != nil {
		return err
	}
	if len(left) > 0 {
		units = append(units, *t.orphan)
	}
	argv := slices.Clone(t.remove[:len(t.remove)-1])
	var known []tool
	for _, u := range units {
		props, err := propsOf(ctx, u, run)
		if err != nil {
			return err
		}
		if props["LoadState"] != "not-found" {
			known = append(known, u)
			argv = append(argv, unitOf(u))
		}
	}
	if len(known) == 0 {
		return nil
	}
	if err := must(ctx, run, argv); err != nil {
		return err
	}
	for _, u := range known {
		props, err := propsOf(ctx, u, run)
		if err != nil {
			return err
		}
		if props["UnitFileState"] == "enabled" {
			return stillEnabled(t, unitOf(u))
		}
	}
	return nil
}

// enablePlist writes the plan's plist where launchd takes it at the next login, or at boot for a
// System plan, unless launchd's list has its label as disabled. A plist on disk that is not the
// plan's, of a label launchd holds, is left: an Install after such a write would find it unchanged
// and leave the old job running.
func enablePlist(ctx context.Context, t tool, p Plan, run Runner) error {
	old, err := takable(ctx, t, p, run)
	if err != nil {
		return err
	}
	if old != nil && !bytes.Equal(old, p.Files[0].Bytes()) {
		held, err := ask(ctx, "darwin", t, run)
		if err != nil {
			return err
		}
		if held.Installed {
			return refuse("launchd holds %s by the plist at %s, which is not the plan's, and has to drop it to take the plan's: Install the plan, which boots it out and bootstraps it again", p.Name, p.Files[0].Path)
		}
	}
	if err := makeLog(p.Log); err != nil {
		return err
	}
	_, err = write(p.Files)
	return err
}

// disablePlist removes the plan's plist, so launchd finds none at the next login or boot. A plist of
// another Label is left, as samePlist says.
func disablePlist(p Plan) error {
	if old, err := samePlist(p); err != nil || old == nil {
		return err
	}
	if err := os.Remove(p.Files[0].Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the plist %s could not be removed, so launchd takes it at the next login: %w", p.Files[0].Path, err)
	}
	return nil
}

// triggered is the plan with each trigger of its task on or off, once its task is one Install takes.
func triggered(p Plan, on bool) (Plan, error) {
	f := p.Files[0]
	if err := percentFree(f.Body); err != nil {
		return Plan{}, err
	}
	r := triggerReader{body: f.Body, on: strconv.FormatBool(on)}
	if err := walkXML(f.Body, notTaskXML, taskCharset, r.token); err != nil {
		return Plan{}, err
	}
	if !r.found {
		return Plan{}, refuseLogin("the task %s has no trigger, so Task Scheduler has nothing to start it by", p.Name)
	}
	r.copyTo(len(r.body))
	f.Body = r.out.String()
	p.Files = []File{f}
	return p, nil
}

// triggerReader copies a task's XML to out as it reads it, giving each trigger one Enabled, on, as
// its first element, where the task schema has it, in place of any it holds.
type triggerReader struct {
	body, on string
	out      strings.Builder
	copied   int      // how much of body is in out or passed over
	last     int      // where the token before this one ended, so where this one begins
	open     []string // the elements open now, the root first
	found    bool     // a trigger has begun
}

func (r *triggerReader) copyTo(end int) {
	r.out.WriteString(r.body[r.copied:end])
	r.copied = end
}

// token refuses a trigger that is not at login or boot: a timed one that is off fires no more at once,
// which is not a unit left as it runs.
func (r *triggerReader) token(d *xml.Decoder, tok xml.Token) error {
	begin, end := r.last, int(d.InputOffset())
	r.last = end
	switch tok := tok.(type) {
	case xml.StartElement:
		r.open = append(r.open, tok.Name.Local)
		switch {
		case r.inTrigger(3):
			if tok.Name.Local != "LogonTrigger" && tok.Name.Local != "BootTrigger" {
				return refuseLogin("the task has a %s, and only a LogonTrigger or a BootTrigger starts it at login or boot", tok.Name.Local)
			}
			r.found = true
			r.begin(begin, end)
		case r.inTrigger(4) && tok.Name.Local == "Enabled":
			r.copyTo(begin)
		}
	case xml.EndElement:
		if r.inTrigger(4) && tok.Name.Local == "Enabled" {
			r.copied = end
		}
		r.open = r.open[:len(r.open)-1]
	}
	return nil
}

// inTrigger is whether the innermost open element is depth deep in a task's Triggers: 3 for a
// trigger, 4 for an element of one.
func (r *triggerReader) inTrigger(depth int) bool {
	return len(r.open) == depth && r.open[1] == "Triggers"
}

// begin copies the start tag of a trigger, body[begin:end], and its Enabled after it, by the tag's own
// namespace prefix. A tag that closes itself is given an end tag.
func (r *triggerReader) begin(begin, end int) {
	tag := r.body[begin:end]
	name := tag[1 : 1+strings.IndexAny(tag[1:], " \t\r\n/>")]
	prefix := name[:strings.IndexByte(name, ':')+1]
	enabled := "<" + prefix + "Enabled>" + r.on + "</" + prefix + "Enabled>"
	if !strings.HasSuffix(tag, "/>") {
		r.copyTo(end)
		r.out.WriteString(enabled)
		return
	}
	r.copyTo(end - len("/>"))
	r.out.WriteString(">" + enabled + "</" + name + ">")
	r.copied = end
}
