package service

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Install writes the plan's files and has the system's tool take the unit, then asks the tool and
// returns an error unless the unit is installed and enabled. Installing again what is installed
// leaves it as one install does: on macOS a label whose plist is unchanged is left alone, and one
// whose plist changed is booted out, and the new plist written and bootstrapped once launchd holds the
// label no more: a label it still holds when the wait for that ends is ErrStillHeld, with nothing
// written. When the write or the bootstrap fails, the plist that was on disk before is put back and
// bootstrapped again, or the new one removed when there was none, and the error returned; but where
// launchd may have taken the new plist all the same, that one stays and the error says so: when ctx has
// ended by then, whose error it matches, and when launchd holds the label after a bootstrap that failed,
// as by a Runner that gives up by itself, or cannot be asked whether it does. An Install cut short on
// macOS, so or by the end of the caller, can leave the service down until the next login, or boot for a
// System plan; the same Install again finishes it. So a changed plan is installed from outside the
// service: its own program is ended by the bootout, before the new plist is written. A
// label launchd holds whose plist is gone, as Disable leaves it, counts as changed, so its program is
// restarted; Enable puts the plist back and restarts nothing. On macOS a label disabled on launchd's
// own list is refused as ErrOnDisabledList, before anything is written or booted out and whether or
// not its plist changed, so an Install at each start of a program returns it while the program goes
// on. On Windows the task's XML is written to a new folder in the system's temp folder, read there by
// schtasks, and the folder removed whether or not schtasks took the task; a caller whose token is
// elevated without Administrators is refused every install, of either scope, before anything is
// written or run. On Linux a plan whose unit is <stem>.service and that names no <stem>.socket drops a
// socket unit of that name in the scope's folders first, as Remove drops a socket unit, so the socket
// an earlier plan of the Description listened on is closed when the Description no longer names one.
// When a socket unit is added, its file changed or one dropped, the unit and the socket unit it had are
// stopped first if they run, so each starts anew on the new socket; the socket unit is then to be
// active as well. The file of the one dropped goes once the unit is stopped, so the same Install again
// finishes one that was cut short or whose stop failed.
//
// Of a service that only its socket starts (Description.OnDemand) Install runs no program: it has the
// system listen, after a Stop too. When nothing of it changed, a program a connection started goes on.
// In the place of the same service as it starts at login or boot, it ends the program and takes the
// service off what starts there: on Linux it has systemctl disable the service, and enables its socket
// unit alone. The same Description without OnDemand, installed again, starts at login or boot, and now.
func Install(ctx context.Context, p Plan, run Runner) error {
	return install(ctx, here(), p, run)
}

// Remove has the system's tool drop the unit when it holds it, in whatever state it holds it,
// removes the plan's files, then asks the tool and returns an error if it still holds the unit. On
// Windows there is no file to remove. On Linux the files are removed even when the tool fails to
// drop the unit, and that failure is returned; a unit systemctl did not disable has the enable
// links its [Install] section names removed by the package. Each socket unit of the plan is dropped
// before its unit, so no connection starts the program again, and a stop that failed is returned
// even when the disable ran, as the program may still run. A socket unit <stem>.socket in the scope's
// folders that a plan for <stem>.service does not name is dropped too, as Install drops it. On macOS
// a plist on disk is booted out by its path, so the Label it holds is dropped whatever it is, and a
// plist whose bootout failed is kept, so a removal again can boot out what it loaded. After a
// bootout Remove waits until launchd holds the label no more, and where it still does when the wait
// ends, the plist is kept too and the error is ErrStillHeld. Removing what is not installed succeeds.
// A plan of Stored's whose Files[0].Body is empty names whatever unit the system holds by that name,
// which may not be the caller's. Remove removes the mark of a Move cut short, as Stop does.
func Remove(ctx context.Context, p Plan, run Runner) error {
	return remove(ctx, here(), p, run)
}

// Query is what the system's tool answers about the unit, read from its machine answers alone:
// systemctl show's properties, schtasks' exit code and the task's XML, and launchctl print's exit
// code; but launchd's list of disabled labels is read as launchctl print-disabled prints it. On
// Linux a plan with a socket unit is Installed and Enabled only when the socket unit is too, and
// Active is its unit's; a service that only its socket starts is Enabled where systemd answers that it
// is static, and not where it answers enabled, as a link is left that starts it at login or boot. On macOS a label launchd does not hold whose plist is on disk as
// the plan writes it, as Stop and Enable leave it, is Installed and Enabled: launchd takes that plist
// again at the next login, or at boot for a System plan. One it holds with no plist at the plan's
// path, as Disable leaves it, is Installed and not Enabled, and so is one disabled on launchd's list,
// which is read when a plist is there; a list that cannot be read is an error. On Windows a task
// whose triggers are all off is not Enabled, and one that has none is as its Settings say; an answer
// that is not a single task in the form Task Scheduler prints is an error.
func Query(ctx context.Context, p Plan, run Runner) (State, error) {
	return query(ctx, here(), p, run)
}

func install(ctx context.Context, h host, p Plan, run Runner) error {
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
	if h.goos == "darwin" {
		if _, err := takable(ctx, t, p, run); err != nil {
			return err
		}
	}
	if err := makeLog(p.Log); err != nil {
		return err
	}
	var orphan *tool
	switch h.goos {
	case "windows":
		if err := percentFree(p.Files[0].Body); err != nil {
			return err
		}
		err = createTask(ctx, h, p, run)
	case "darwin":
		err = installPlist(ctx, t, p, run)
	default:
		orphan, err = installUnits(ctx, h, t, p, run)
	}
	if err != nil {
		return err
	}
	if err := confirmInstalled(ctx, h.goos, t, p, run); err != nil {
		return err
	}
	if err := orphanGone(ctx, t, orphan, run); err != nil {
		return err
	}
	return startedAnew(h.goos, p)
}

// installUnits has systemd take the plan's files and start its units. It gives the socket unit of an
// earlier plan that it dropped, as dropOrphan does. That unit's file goes only once the service is
// stopped (restage): by it an Install after a cut, or after a stop that failed, finds that the service
// may still run on the socket the plan no longer names.
func installUnits(ctx context.Context, h host, t tool, p Plan, run Runner) (*tool, error) {
	left, err := stopOrphan(ctx, h, t, run)
	if err != nil {
		return nil, err
	}
	if err := restage(ctx, t, p, len(left) > 0, run); err != nil {
		return nil, err
	}
	orphan, err := removeOrphan(t, left)
	if err != nil {
		return nil, err
	}
	if _, err := write(p.Files); err != nil {
		return nil, err
	}
	return orphan, mustAll(ctx, run, t.reload, t.off, t.install)
}

// installPlist has launchd take the plan's plist, and leaves a label it holds by that plist alone. Any
// other label it holds is booted out before the plist is written, so at no step is there a plist on
// disk while launchd holds the label by another one: an Install after a cut would take it for the one
// launchd holds, and leave the old program running. A bootout that fails has written nothing, and
// after a write or a bootstrap that fails the service is put back as it was (plistBack). Not so where
// launchd may have taken the new plist all the same (newStays): it stays, for the same call to finish.
func installPlist(ctx context.Context, t tool, p Plan, run Runner) error {
	old, err := samePlist(p) // the plist on disk before the write; nil when there was none
	if err != nil {
		return err
	}
	same := old != nil && bytes.Equal(old, p.Files[0].Bytes())
	held, err := holds(ctx, t, p.Name, run)
	if err != nil || held && same {
		return err
	}
	if held {
		if err := bootout(ctx, t, p.Name, t.remove, run); err != nil {
			return err
		}
	}
	_, err = write(p.Files)
	wrote := err == nil
	if wrote {
		err = loadPlist(ctx, t, p.Name, run)
	}
	if err == nil || same {
		return err
	}
	if stays := newStays(ctx, t, p.Name, wrote, run); stays != nil {
		return fmt.Errorf("%w: %w", stays, err)
	}
	return errors.Join(err, plistBack(ctx, t, p, old, held, run))
}

// newStays is why the new plist of label stays on disk after an Install that failed, and nil when launchd
// does not have it. Once ctx has ended launchd can be asked no more. Else it is asked when the plist was
// written (wrote), as a bootstrap can fail for the caller alone, and an unread answer leaves it in doubt.
func newStays(ctx context.Context, t tool, label string, wrote bool, run Runner) error {
	var held bool
	var err error
	if wrote && ctx.Err() == nil {
		held, err = holds(ctx, t, label, run)
	}
	const finishes = "and the same call finishes it"
	switch cerr := ctx.Err(); {
	case cerr != nil:
		return fmt.Errorf("the install of %s was cut short, %s (%w)", label, finishes, cerr)
	case err != nil:
		return fmt.Errorf("whether launchd took the new plist of %s could not be read, %s (%w)", label, finishes, err)
	case held:
		return fmt.Errorf("launchd holds %s by the new plist all the same, %s", label, finishes)
	}
	return nil
}

// plistBack puts old, the plist on disk before an Install that failed, back in its place, and has
// launchd load it again when launchd held the label (held). Where there was none it removes the new one.
func plistBack(ctx context.Context, t tool, p Plan, old []byte, held bool, run Runner) error {
	if err := putBack(p.Files[0].Path, old); err != nil || old == nil || !held {
		return err
	}
	if err := loadPlist(ctx, t, p.Name, run); err != nil {
		return fmt.Errorf("the service was not started again from the plist before, which is on disk: %w", err)
	}
	return nil
}

// confirmInstalled fails unless the system answers that the plan's unit, and each of its socket
// units, is installed and enabled, and that each socket unit is active, so it listens.
func confirmInstalled(ctx context.Context, goos string, t tool, p Plan, run Runner) error {
	now, err := askEach(ctx, goos, t, run)
	if err != nil {
		return err
	}
	return confirm(t, p, now, true)
}

// confirm is confirmInstalled of the states now, of the plan's unit and then its socket units, and
// asks that each socket unit is active only when it is to listen now (listens).
func confirm(t tool, p Plan, now []State, listens bool) error {
	for i, st := range now {
		what := "it"
		if i > 0 {
			what = "its socket unit " + unitOf(t.also[i-1])
		}
		if !st.Installed || !st.Enabled {
			return fmt.Errorf("%s took %s, and then answers that %s is installed: %t, enabled: %t", t.query[0], p.Name, what, st.Installed, st.Enabled)
		}
		if i > 0 && listens && !st.Active {
			return fmt.Errorf("%s took %s, and then answers that %s is not active, so nothing listens on its socket", t.query[0], p.Name, what)
		}
	}
	return nil
}

// askEach is ask of the plan's unit and then of each of its socket units (tool.also).
func askEach(ctx context.Context, goos string, t tool, run Runner) ([]State, error) {
	var states []State
	for _, u := range append([]tool{t}, t.also...) {
		st, err := ask(ctx, goos, u, run)
		if err != nil {
			return nil, err
		}
		states = append(states, st)
	}
	return states, nil
}

// createTask has schtasks take the task from its XML, written to a folder made for it alone in the
// system's temp folder and removed on every way out, so the package keeps no file of a task. On
// Windows the folder is the user's alone from its making, and an elevated caller's, of any scope,
// the Administrators' and SYSTEM's alone in the system's own temp folder, so not the caller's token
// that is not elevated either (taskGrants, taskRoots); its descriptor is read back, and it is held
// by a handle that shares no delete from then until it is removed by that handle; task.xml is made
// by it with the folder's descriptor, and schtasks is given the path the handle names, through no
// junction. So no other account or token the temp folder grants may write, remove or make a file
// in it, or rename it away and put another at its path, before schtasks reads it (makeTaskFolder).
// The file is still made new, never one already there: such a file fails the install.
func createTask(ctx context.Context, h host, p Plan, run Runner) (err error) {
	if h.elevated && !h.admin {
		return refuse(elevatedWithoutAdmins)
	}
	f, err := makeTaskFolder(h)
	if err != nil {
		return fmt.Errorf("a folder for the task's XML could not be made: %w", err)
	}
	defer func() {
		if rerr := f.remove(); rerr != nil {
			err = errors.Join(err, fmt.Errorf("the task's temp folder %s is left: %w", f.dir, rerr))
		}
	}()
	path := filepath.Join(f.dir, "task.xml")
	h.staging(f.dir)
	if err := f.write("task.xml", p.Files[0].Bytes()); err != nil {
		return fmt.Errorf("the task's XML could not be written to %s: %w", path, err)
	}
	return must(ctx, run, createArgv(p.Name, path))
}

// bootstrap has launchd take the plist of label: a label it does not hold is bootstrapped, a held one
// whose plist changed is booted out and, once launchd holds it no more, bootstrapped again, and a
// held one whose plist is unchanged is left alone.
func bootstrap(ctx context.Context, t tool, label string, changed bool, run Runner) error {
	held, err := holds(ctx, t, label, run)
	if err != nil || held && !changed {
		return err
	}
	if held {
		if err := bootout(ctx, t, label, t.remove, run); err != nil {
			return err
		}
	}
	return loadPlist(ctx, t, label, run)
}

// loadPlist bootstraps the plist on disk of label, which launchd was just said not to hold. A bootstrap
// that is refused says so: launchctl exits 5 for a label that is held, and for other causes too, so its
// exit alone does not say which.
func loadPlist(ctx context.Context, t tool, label string, run Runner) error {
	if err := must(ctx, run, t.install); err != nil {
		return fmt.Errorf("%w; launchd held no %s/%s when it was asked just before", err, t.session, label)
	}
	return nil
}

func remove(ctx context.Context, h host, p Plan, run Runner) error {
	t, err := toolOf(h, p, run, true)
	if err != nil {
		return err
	}
	if err := dropMark(p); err != nil {
		return err
	}
	var errs []error
	var orphan *tool
	switch h.goos {
	case "darwin":
		if err := dropLaunchd(ctx, t, p, run); err != nil {
			return fmt.Errorf("%w; the plist %s is kept, so a removal again can boot out what it loaded", err, p.Files[0].Path)
		}
	case "linux":
		var err error
		orphan, err = dropOrphan(ctx, h, t, run)
		errs = append(errs, err, dropUnits(ctx, h, t, p.Files, run))
	default:
		errs = append(errs, dropTask(ctx, t, run))
	}
	// The files go and the tool reloads even when the drop fails, so a unit the tool refused to
	// load leaves nothing of the plan's behind. A Windows plan has no file on disk.
	for _, f := range p.Files {
		if h.goos == "windows" {
			break
		}
		if err := os.Remove(f.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("the unit's file %s could not be removed: %w", f.Path, err))
		}
	}
	errs = append(errs, mustAll(ctx, run, t.reload))
	if err := errors.Join(errs...); err != nil {
		return err
	}
	now, err := askEach(ctx, h.goos, t, run)
	if err != nil {
		return err
	}
	for _, st := range now {
		if st.Installed {
			return fmt.Errorf("%s dropped %s, and then answers that it still holds it", t.remove[0], p.Name)
		}
	}
	return orphanGone(ctx, t, orphan, run)
}

func query(ctx context.Context, h host, p Plan, run Runner) (State, error) {
	t, err := toolOf(h, p, run, false)
	if err != nil {
		return State{}, err
	}
	now, err := statesOf(ctx, h.goos, t, p, run)
	if err != nil {
		return State{}, err
	}
	st := now[0]
	for _, s := range now[1:] {
		st.Installed = st.Installed && s.Installed
		st.Enabled = st.Enabled && s.Enabled
	}
	return st, nil
}

// statesOf is askEach with the plist on disk read on macOS, where the tool answers for this login
// alone and the plist for the next: a label launchd holds is enabled when there is a plist, and one
// it does not hold is installed and enabled when the plist is the plan's (parked), unless launchd's
// list has the label as disabled, which is asked only of a unit that is enabled without it.
func statesOf(ctx context.Context, goos string, t tool, p Plan, run Runner) ([]State, error) {
	now, err := askEach(ctx, goos, t, run)
	if err != nil || goos != "darwin" {
		return now, err
	}
	if now[0].Installed {
		now[0].Enabled, err = plistThere(p)
	} else {
		var ok bool
		ok, err = parked(p)
		now[0] = State{Installed: ok, Enabled: ok}
	}
	if err != nil || !now[0].Enabled {
		return now, err
	}
	listed, err := onDisabledList(ctx, t, p, run)
	now[0].Enabled = !listed
	return now, err
}

// takable is what Install and Enable refuse on macOS before anything is written: a log that is not
// taken (logFree), another Label's plist (samePlist, whose plist it gives) and a label on launchd's
// list (offList), which is asked last, so the first two run nothing.
func takable(ctx context.Context, t tool, p Plan, run Runner) ([]byte, error) {
	if err := logFree(p.Log); err != nil {
		return nil, err
	}
	old, err := samePlist(p)
	if err != nil {
		return nil, err
	}
	return old, offList(ctx, t, p, run)
}

// offList refuses a plan whose label is disabled on launchd's list, naming the command that enables
// it there.
func offList(ctx context.Context, t tool, p Plan, run Runner) error {
	listed, err := onDisabledList(ctx, t, p, run)
	if err != nil || !listed {
		return err
	}
	return onList{fmt.Sprintf("launchd has %s as disabled on its own list of disabled labels, which outlives a login and a boot, and takes no plist of it while it is; nothing was written or booted out. To enable it there, run: launchctl enable %s/%s", p.Name, t.session, p.Name)}
}

// onDisabledList is whether launchd's list of disabled labels, in the plan's domain, has the plan's
// label as disabled.
func onDisabledList(ctx context.Context, t tool, p Plan, run Runner) (bool, error) {
	out, _, err := ran(ctx, run, t.disabled, 0)
	if err != nil {
		return false, err
	}
	listed, err := readDisabled(out, p.Name)
	if err != nil {
		return false, fmt.Errorf("%s: %w", strings.Join(t.disabled, " "), err)
	}
	return listed, nil
}

// readDisabled is whether the list launchctl print-disabled prints has label as disabled. It is one
// line a label, "<label>" => disabled or => enabled, between disabled services = { and }, and a label
// with no line was never disabled. Output with no whole list, or another word for the label, is an
// error, which quotes no other label's line.
func readDisabled(out []byte, label string) (bool, error) {
	open, listed := false, false
	for line := range strings.Lines(string(out)) {
		words := strings.Fields(line)
		switch {
		case slices.Equal(words, []string{"disabled", "services", "=", "{"}):
			open = true
		case !open || len(words) == 0:
		case words[0] == "}":
			return listed, nil
		case words[0] == strconv.Quote(label):
			listed = slices.Equal(words[1:], []string{"=>", "disabled"})
			if !listed && !slices.Equal(words[1:], []string{"=>", "enabled"}) {
				return false, fmt.Errorf("the list of disabled labels says neither disabled nor enabled of %s: %q", label, strings.TrimSpace(line))
			}
		}
	}
	return false, errors.New("it printed no whole list of disabled labels")
}

// dropUnits drops each of the plan's socket units, then its unit, as dropSystemd does, so no socket
// starts the unit again once it is stopped; it removes the enable links of each one systemctl did not
// disable (unlink), a socket unit's from its own file and the plan's unit's from each other file. A
// stop that failed is returned whether or not the disable ran, as the unit's program may still run.
func dropUnits(ctx context.Context, h host, t tool, files []File, run Runner) error {
	var sockets []string
	for _, s := range t.also {
		sockets = append(sockets, unitOf(s))
	}
	var errs []error
	for i, u := range append(slices.Clone(t.also), t) {
		disabled, err := dropSystemd(ctx, u, run)
		if disabled {
			errs = append(errs, err)
			continue
		}
		var own []File
		for _, f := range files {
			base := filepath.Base(f.Path)
			if (i < len(sockets) && base == sockets[i]) || (i == len(sockets) && !slices.Contains(sockets, base)) {
				own = append(own, f)
			}
		}
		gone, lerr := unlink(t.links, own, h.linkReader())
		if err != nil && len(gone) > 0 {
			err = fmt.Errorf("%w; the package removed the enable links %s itself", err, strings.Join(gone, ", "))
		}
		errs = append(errs, err, lerr)
	}
	return errors.Join(errs...)
}

// dropOrphan drops the socket unit an earlier plan of the same Description wrote and this plan no
// longer names (tool.orphan) when a file of its name is in one of the scope's folders: systemd would
// go on listening on its address and start the service there on a connection, and keep it enabled
// for the next service of the name. It is stopped and disabled as dropUnits drops a socket unit, its
// enable links removed by the package where systemctl did not disable it, and its files removed once
// the stop and the disable succeed, so an Install or a Remove again finds what failed. Only that one
// name is touched, and nothing is run when no file of it is there. It gives the orphan to ask once the
// tool has reloaded (orphanGone), and nil when there was none.
func dropOrphan(ctx context.Context, h host, t tool, run Runner) (*tool, error) {
	files, err := stopOrphan(ctx, h, t, run)
	if err != nil {
		return nil, err
	}
	return removeOrphan(t, files)
}

// stopOrphan is dropOrphan up to the files, which it gives and leaves, none when there are none.
func stopOrphan(ctx context.Context, h host, t tool, run Runner) ([]File, error) {
	files, err := orphanFiles(t)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	unit := unitOf(*t.orphan)
	disabled, err := dropSystemd(ctx, *t.orphan, run)
	if !disabled {
		gone, lerr := unlink(t.links, files, h.linkReader())
		if err != nil && len(gone) > 0 {
			err = fmt.Errorf("%w; the package removed the enable links %s itself", err, strings.Join(gone, ", "))
		}
		err = errors.Join(err, lerr)
	}
	if err != nil {
		return nil, fmt.Errorf("the socket unit %s, which the plan no longer names, could not be dropped, and its file is kept: %w", unit, err)
	}
	return files, nil
}

// removeOrphan removes files, those of the socket unit stopOrphan stopped, and gives that unit, or nil
// when there are none.
func removeOrphan(t tool, files []File) (*tool, error) {
	if len(files) == 0 {
		return nil, nil
	}
	for _, f := range files {
		if err := os.Remove(f.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("the socket unit's file %s, which the plan no longer names, could not be removed: %w", f.Path, err)
		}
	}
	return t.orphan, nil
}

// orphanFiles are the files of the socket unit an earlier plan left (tool.orphan) in the scope's
// folders, and none when the plan has no such unit.
func orphanFiles(t tool) ([]File, error) {
	if t.orphan == nil {
		return nil, nil
	}
	var files []File
	for _, dir := range t.folders {
		path := filepath.Join(dir, unitOf(*t.orphan))
		body, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("the socket unit %s, which the plan no longer names, could not be read: %w", path, err)
		}
		files = append(files, File{Path: path, Body: string(body)})
	}
	return files, nil
}

// restage stops, before a Linux install writes its files, what would keep a socket the plan
// changes from reaching its program. When the plan's unit is on disk from an earlier install and a
// socket unit of the plan is new or its file differs, or an earlier plan's was dropped (changed),
// it stops each socket unit whose file differs and that is active, so it binds the new file's
// address when started again, and then the plan's unit when it is active: systemd refuses to start
// a socket unit whose service runs, and a service that runs keeps the socket it was passed. The
// install's enable --now then starts each anew. A first install, and one that changes no socket,
// stop nothing. Before a service that only its socket starts takes the place of one that started at
// login or boot, each of them that runs is stopped, whatever its socket (endLogin).
func restage(ctx context.Context, t tool, p Plan, changed bool, run Runner) error {
	if was, err := startedAtLogin(t, p); err != nil {
		return err
	} else if was {
		return endLogin(ctx, t, p, run)
	}
	if _, err := os.Lstat(fileOf(p, p.Name).Path); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("the unit %s could not be read: %w", p.Name, err)
	}
	var stop [][]string
	for _, u := range t.also {
		f := fileOf(p, unitOf(u))
		have, err := os.ReadFile(f.Path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			changed = true
		case err != nil:
			return fmt.Errorf("the socket unit %s could not be read: %w", f.Path, err)
		case !bytes.Equal(have, f.Bytes()):
			changed = true
			if st, err := ask(ctx, "linux", u, run); err != nil {
				return err
			} else if st.Active {
				stop = append(stop, u.stop)
			}
		}
	}
	if !changed {
		return nil
	}
	if st, err := ask(ctx, "linux", t, run); err != nil {
		return err
	} else if st.Active {
		stop = append(stop, t.stop)
	}
	if err := mustAll(ctx, run, stop...); err != nil {
		return fmt.Errorf("a socket of %s changed, and what holds the one it had could not be stopped: %w", p.Name, err)
	}
	return nil
}

// fileOf is the plan's file whose name is unit, and an empty File when it has none.
func fileOf(p Plan, unit string) File {
	for _, f := range p.Files {
		if filepath.Base(f.Path) == unit {
			return f
		}
	}
	return File{}
}

// orphanGone fails when the tool, once reloaded, still holds the socket unit dropOrphan dropped.
func orphanGone(ctx context.Context, t tool, orphan *tool, run Runner) error {
	if orphan == nil {
		return nil
	}
	st, err := ask(ctx, "linux", *orphan, run)
	if err == nil && st.Installed {
		err = fmt.Errorf("%s dropped the socket unit %s, which the plan no longer names, and then answers that it still holds it", t.query[0], unitOf(*orphan))
	}
	return err
}

// toolOf is the plan's argv on h once the plan is checked for a call that changes the unit or only
// reads it (changes), and ErrAbsent where there is no tool.
func toolOf(h host, p Plan, run Runner, changes bool) (tool, error) {
	if managerOf(h.goos) == ManagerNone {
		return tool{}, errAbsent
	}
	if h.err != nil {
		return tool{}, h.err
	}
	folders, err := h.scope(p.Scope, changes)
	if err != nil {
		return tool{}, err
	}
	if err := p.check(h, run, folders); err != nil {
		return tool{}, err
	}
	t := toolFor(h.goos, h.uid, p, folders)
	t.waits = h.bootoutWaits()
	return t, nil
}

func must(ctx context.Context, run Runner, argv []string) error {
	_, _, err := ran(ctx, run, argv, 0)
	return err
}

// ran runs argv, and returns what it printed and its exit code when it could be run and exited 0 or
// one of also, and an error otherwise.
func ran(ctx context.Context, run Runner, argv []string, also ...int) ([]byte, int, error) {
	out, code, err := run(ctx, argv)
	if err != nil {
		return nil, 0, fmt.Errorf("%s could not be run: %w", strings.Join(argv, " "), err)
	}
	if code != 0 && !slices.Contains(also, code) {
		return nil, 0, fmt.Errorf("%s exited %d: %s", strings.Join(argv, " "), code, bytes.TrimSpace(out))
	}
	return out, code, nil
}

// mustAll is must of each argv in order that is not empty.
func mustAll(ctx context.Context, run Runner, argvs ...[]string) error {
	for _, argv := range argvs {
		if len(argv) == 0 {
			continue
		}
		if err := must(ctx, run, argv); err != nil {
			return err
		}
	}
	return nil
}

// dropTask has schtasks delete the task when it holds it, going by the exit code of its /query alone:
// 1 is a task it does not hold, and one whose XML readTask refuses is deleted all the same.
func dropTask(ctx context.Context, t tool, run Runner) error {
	_, code, err := ran(ctx, run, t.query, 1)
	if err != nil || code != 0 {
		return err
	}
	return must(ctx, run, t.remove)
}

// dropSystemd stops the unit when it is active and disables it when systemd knows it, going by
// systemd's properties as they are: a unit whose file systemd refused (a LoadState of bad-setting or
// error) can still be enabled, and systemd stops only a unit that is active. It says whether a
// disable ran and exited 0.
func dropSystemd(ctx context.Context, t tool, run Runner) (bool, error) {
	props, err := propsOf(ctx, t, run)
	if err != nil {
		return false, err
	}
	var stopErr error
	if runs(props) {
		stopErr = must(ctx, run, t.stop)
	}
	if props["LoadState"] == "not-found" {
		return false, stopErr
	}
	if err := must(ctx, run, t.remove); err != nil {
		return false, errors.Join(stopErr, err)
	}
	return true, stopErr
}

// propsOf is the properties systemctl show gives of the unit t asks for, as they are.
func propsOf(ctx context.Context, t tool, run Runner) (map[string]string, error) {
	out, _, err := ran(ctx, run, t.query, 0)
	if err != nil {
		return nil, err
	}
	return parseSystemd(out)
}

// runs is whether systemd has a unit of these properties in any state but stopped or failed.
func runs(props map[string]string) bool {
	return props["ActiveState"] != "inactive" && props["ActiveState"] != "failed"
}

// unlink removes each link systemctl enable makes in folder for the plan's units, as each unit's
// [Install] section names them, that is still there: a symbolic link to a file of the unit's name,
// and nothing else, as readlink reads it. It gives the links it removed.
func unlink(folder string, files []File, readlink func(string) (string, error)) ([]string, error) {
	var gone []string
	var errs []error
	for _, f := range files {
		unit := filepath.Base(f.Path)
		for _, link := range links(folder, unit, f.Body) {
			// Readlink fails on a path that is no symbolic link, so a file there is left.
			if to, err := readlink(link); err != nil || filepath.Base(to) != unit {
				continue
			}
			if err := os.Remove(link); err != nil {
				errs = append(errs, fmt.Errorf("the enable link %s could not be removed: %w", link, err))
				continue
			}
			gone = append(gone, link)
		}
	}
	return gone, errors.Join(errs...)
}

// linkSuffix is the folder suffix of an [Install] key whose targets systemctl enable links a unit
// into, and false for any other key.
func linkSuffix(key string) (string, bool) {
	switch key {
	case "WantedBy":
		return ".wants", true
	case "RequiredBy":
		return ".requires", true
	case "UpheldBy":
		return ".upholds", true
	}
	return "", false
}

// links are the paths in folder where systemctl enable links unit, from the [Install] section of its
// body: <target>.wants/<unit> for WantedBy, .requires for RequiredBy, .upholds for UpheldBy, and
// <alias> for Alias. A target or an alias that is not a name the package takes is left out.
func links(folder, unit, body string) []string {
	var out []string
	for _, in := range installs(body) {
		if checkName(in.name) != nil {
			continue
		}
		if in.key == "Alias" {
			out = append(out, filepath.Join(folder, in.name))
		} else if suffix, ok := linkSuffix(in.key); ok {
			out = append(out, filepath.Join(folder, in.name+suffix, unit))
		}
	}
	return out
}

// installLine is one name an [Install] section has systemctl enable link the unit by, and its key.
type installLine struct{ key, name string }

// installs are the names in the [Install] section of a unit's body under a key that makes a link:
// WantedBy, RequiredBy, UpheldBy and Alias.
func installs(body string) []installLine {
	var out []installLine
	section := ""
	for line := range strings.Lines(body) {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
			continue
		case line[0] == '[':
			section = line
			continue
		case section != "[Install]":
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if _, ok := linkSuffix(key); !ok && key != "Alias" {
			continue
		}
		for name := range strings.FieldsSeq(value) {
			out = append(out, installLine{key, name})
		}
	}
	return out
}

// dropLaunchd boots out what the plan's plist loaded. With the plist on disk it asks launchd for the
// plist's own Label, and boots a held one out by the file's path, so a Label other than the plan's
// name is not missed; then it asks for the name, when it differs. With no plist it boots out the
// name, when launchd holds it.
func dropLaunchd(ctx context.Context, t tool, p Plan, run Runner) error {
	body, label, err := onDisk(p.Files[0].Path)
	if err != nil {
		return err
	}
	if body == nil {
		return dropLabel(ctx, t, p.Name, t.remove, run)
	}
	if err := dropLabel(ctx, t, label, t.removeFile, run); err != nil || label == p.Name {
		return err
	}
	return dropLabel(ctx, t, p.Name, t.remove, run)
}

// dropLabel is bootout of label by argv when launchd holds it.
func dropLabel(ctx context.Context, t tool, label string, argv []string, run Runner) error {
	held, err := holds(ctx, t, label, run)
	if err != nil || !held {
		return err
	}
	return bootout(ctx, t, label, argv, run)
}

// samePlist refuses a call that would write or remove a plist on disk whose Label is not the plan's
// name, which launchd may hold and which the package would then no longer find. It gives the plist
// on disk, and nil when there is none.
func samePlist(p Plan) ([]byte, error) {
	body, label, err := onDisk(p.Files[0].Path)
	if err != nil || body == nil {
		return nil, err
	}
	if label != p.Name {
		return nil, fmt.Errorf("the plist %s on disk holds the Label %q, which launchd may hold; remove it with a plan of that name before %s takes its place", p.Files[0].Path, label, p.Name)
	}
	return body, nil
}

// parked is whether the plan's plist is on disk with the very bytes the plan writes, as Stop leaves
// it when it boots out the label: launchd takes such a plist again at the next login, or at boot
// for a System plan, and Start bootstraps it. Any other plist at the path is not the plan's unit.
func parked(p Plan) (bool, error) {
	body, err := os.ReadFile(p.Files[0].Path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("the plist %s could not be read: %w", p.Files[0].Path, err)
	}
	return len(body) > 0 && bytes.Equal(body, p.Files[0].Bytes()), nil
}

// plistThere is whether a plist, of any bytes, is at the plan's path, where launchd takes it at the
// next login or boot.
func plistThere(p Plan) (bool, error) {
	_, err := os.Stat(p.Files[0].Path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("the plist %s could not be read: %w", p.Files[0].Path, err)
	}
	return true, nil
}

// putBack puts the plist that was on disk before a write changed it back at path, or removes the
// new one when there was none, after the bootstrap that should have followed failed: launchd loads at
// the next login what is on disk, and it did not take the new one.
func putBack(path string, old []byte) error {
	if old == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("the new plist %s could not be removed: %w", path, err)
		}
		return nil
	}
	if _, err := write([]File{{Path: path, Body: string(old)}}); err != nil {
		return fmt.Errorf("the old plist could not be put back: %w", err)
	}
	return nil
}

// onDisk is the plist at path and its Label, when the Label is a name the package takes; the plist
// is nil when there is none.
func onDisk(path string) ([]byte, string, error) {
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("the plist %s could not be read: %w", path, err)
	}
	label, err := plistLabel(string(body))
	if err == nil {
		err = checkName(label)
	}
	if err != nil {
		return nil, "", fmt.Errorf("the plist %s on disk: %w", path, err)
	}
	return body, label, nil
}

// plistLabel is the Label of a plist's top dict, and an error when the body is not XML, has no
// Label, has two, gives one that is not a string, or declares a DOCTYPE internal subset (noSubset).
func plistLabel(body string) (string, error) {
	var r plistReader
	err := walkPlist(body, &r.open, r.start)
	switch {
	case err != nil:
		return "", err
	case r.value:
		return "", errors.New("its Label has no value")
	case len(r.label) != 1:
		return "", fmt.Errorf("its top dict has %d Labels, and launchd takes one", len(r.label))
	}
	return r.label[0], nil
}

// walkPlist reads a plist's body as UTF-8, gives each element that begins to start, which reads
// one in the top dict whole and pushes any other onto open, pops open at each end, and refuses a
// DOCTYPE internal subset (noSubset).
func walkPlist(body string, open *[]string, start func(*xml.Decoder, xml.StartElement) error) error {
	return walkXML(body, "it could not be read as XML", asUTF8, func(d *xml.Decoder, tok xml.Token) error {
		switch tok := tok.(type) {
		case xml.StartElement:
			return start(d, tok)
		case xml.EndElement:
			*open = (*open)[:len(*open)-1]
		case xml.Directive:
			return noSubset(tok)
		}
		return nil
	})
}

// walkXML reads body by a decoder whose CharsetReader is charset, and gives each token to each. It
// returns the first error each gives, or one that says notXML for a body it could not read.
func walkXML(body, notXML string, charset func(string, io.Reader) (io.Reader, error), each func(*xml.Decoder, xml.Token) error) error {
	d := xml.NewDecoder(strings.NewReader(body))
	d.CharsetReader = charset
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", notXML, err)
		}
		if err := each(d, tok); err != nil {
			return err
		}
	}
}

// asUTF8 is the CharsetReader of a body that is Go text, so UTF-8 whatever its declaration says.
func asUTF8(_ string, in io.Reader) (io.Reader, error) { return in, nil }

// plistReader is what plistLabel has read so far.
type plistReader struct {
	open  []string // the names of the elements open, below the top dict's
	label []string // each Label of the top dict
	value bool     // the last key of the top dict is Label, and its value is next
}

// start reads an element that begins: one in the top dict whole, as a key or a value, and any other
// as one more open.
func (r *plistReader) start(d *xml.Decoder, tok xml.StartElement) error {
	if len(r.open) != 2 || r.open[0] != "plist" || r.open[1] != "dict" {
		r.open = append(r.open, tok.Name.Local)
		return nil
	}
	var text string
	if err := d.DecodeElement(&text, &tok); err != nil {
		return fmt.Errorf("it could not be read as XML: %w", err)
	}
	switch {
	case r.value && tok.Name.Local != "string":
		return fmt.Errorf("its Label is a %s, not a string", tok.Name.Local)
	case r.value:
		r.label = append(r.label, text)
		r.value = false
	case tok.Name.Local == "key":
		r.value = text == "Label"
	}
	return nil
}

// ask runs the query and reads its answer on goos. On macOS a label launchd holds is given as enabled,
// whatever is on disk (statesOf).
func ask(ctx context.Context, goos string, t tool, run Runner) (State, error) {
	absent := 1 // schtasks /query exits 1 for a task it does not hold, whatever the display language
	switch goos {
	case "linux":
		absent = 0 // systemctl show's properties say a unit is missing, and an exit but 0 is an error
	case "darwin":
		absent = 113 // launchctl print exits 113 for a label its domain does not hold
	}
	out, code, err := ran(ctx, run, t.query, absent)
	switch {
	case err != nil:
		return State{}, err
	case code != 0:
		return State{}, nil
	case goos == "linux":
		return readSystemd(out, t.enabledAs())
	case goos == "darwin":
		return State{Installed: true, Enabled: true}, nil
	}
	return readTask(out)
}

// parseSystemd is systemctl show's three properties, one Name=value a line, and an error when one
// is missing.
func parseSystemd(out []byte) (map[string]string, error) {
	props := map[string]string{}
	for line := range strings.Lines(string(out)) {
		if name, value, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "="); ok {
			props[name] = value
		}
	}
	for _, name := range []string{"LoadState", "UnitFileState", "ActiveState"} {
		if _, ok := props[name]; !ok {
			return nil, fmt.Errorf("systemctl show gave no %s for the unit: %q", name, out)
		}
	}
	return props, nil
}

// readSystemd is the state systemctl show's properties give of a unit whose UnitFileState is enabledAs
// when it is enabled (tool.enabledAs), and an error for a unit systemd could not load. systemd gives
// ActiveState for a unit it does not hold too, so Active is known either way.
func readSystemd(out []byte, enabledAs string) (State, error) {
	props, err := parseSystemd(out)
	if err != nil {
		return State{}, err
	}
	st := State{Active: props["ActiveState"] == "active", ActiveKnown: true}
	switch load := props["LoadState"]; load {
	case "not-found":
		return st, nil
	case "loaded", "masked":
	default:
		return State{}, fmt.Errorf("systemd could not load the unit: its LoadState is %s", load)
	}
	st.Installed, st.Enabled = true, props["UnitFileState"] == enabledAs
	return st, nil
}

// readTask reads the Enabled of a task's Settings and of each of its triggers from schtasks /query
// /xml, in UTF-16 or in UTF-8; one that names no Enabled is enabled, as the task schema says. A task
// whose triggers are all off is not enabled; one that has none is as its Settings say. The answer is
// read to its end, and one that is not a single task in the form Task Scheduler prints is an error
// (taskAnswer).
func readTask(out []byte) (State, error) {
	var r taskAnswer
	text, err := taskText(out)
	if err == nil {
		err = walkXML(text, "it could not be read as XML", nil, r.token)
	}
	if err == nil && !r.began {
		err = errors.New("it holds no element")
	}
	if err != nil {
		return State{}, fmt.Errorf("schtasks gave no task in the form Task Scheduler prints, and the console's code page may have changed the task's text: %w", err)
	}
	enabled, err := isOn("Settings", r.settings)
	if err != nil {
		return State{}, err
	}
	triggered := len(r.triggers) == 0
	for _, trigger := range r.triggers {
		on, err := isOn("triggers", trigger)
		if err != nil {
			return State{}, err
		}
		triggered = triggered || on
	}
	return State{Installed: true, Enabled: enabled && triggered}, nil
}

// taskText is the task schtasks printed as UTF-8 text without its declaration, each & that begins no
// reference written as &amp;. A text that holds a comment, a CDATA section, a directive or a processing
// instruction is refused. Task Scheduler prints none in a task the package writes; the Data of another
// program's ComHandler can hold a CDATA section, and Query of such a task is an error.
func taskText(out []byte) (string, error) {
	text := string(bytes.TrimPrefix(out, []byte{0xEF, 0xBB, 0xBF}))
	if rest, ok := bytes.CutPrefix(out, []byte{0xFF, 0xFE}); ok {
		units := make([]uint16, len(rest)/2)
		for i := range units {
			units[i] = uint16(rest[2*i]) | uint16(rest[2*i+1])<<8
		}
		text = string(utf16.Decode(units))
	}
	text = strings.ToValidUTF8(text, "�")
	if i := strings.IndexByte(text, '<'); i >= 0 && strings.HasPrefix(text[i:], "<?xml") {
		_, text, _ = strings.Cut(text[i:], "?>")
	}
	for _, mark := range []string{"<!", "<?"} {
		if strings.Contains(text, mark) {
			return "", fmt.Errorf("it holds a %s after its declaration", mark)
		}
	}
	var b strings.Builder
	for {
		before, after, found := strings.Cut(text, "&")
		b.WriteString(before)
		if !found {
			return b.String(), nil
		}
		b.WriteString("&")
		if !beginsReference(after) {
			b.WriteString("amp;")
		}
		text = after
	}
}

// beginsReference is whether s, the text after an &, begins with the rest of an entity or character
// reference, known or not: a # or a letter first, letters and digits after it, and a semicolon.
func beginsReference(s string) bool {
	name, _, ended := strings.Cut(s, ";")
	name, number := strings.CutPrefix(name, "#")
	return ended && name != "" && (number || !unicode.IsDigit(rune(name[0]))) && !strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// taskPart is whether name is a child the task schema gives a Task, each at most once.
func taskPart(name string) bool {
	switch name {
	case "RegistrationInfo", "Triggers", "Principals", "Settings", "Data", "Actions":
		return true
	}
	return false
}

// taskAnswer is what readTask has read so far of the task schtasks printed. Elements are told by their
// local names, whatever their namespace.
type taskAnswer struct {
	began    bool      // the root has begun
	open     []string  // the names of the elements open, the root's first
	parts    []string  // the root's children so far
	settings *string   // the Enabled of Settings, nil when there is none
	triggers []*string // the Enabled of each trigger, nil for one that has none
	text     *string   // the Enabled whose text is read now
}

// token reads one token, and refuses anything but whitespace after the root's end, and an element that
// start refuses.
func (r *taskAnswer) token(_ *xml.Decoder, tok xml.Token) error {
	switch tok := tok.(type) {
	case xml.StartElement:
		return r.start(tok.Name.Local)
	case xml.EndElement:
		r.open, r.text = r.open[:len(r.open)-1], nil
	case xml.CharData:
		if r.began && len(r.open) == 0 && len(bytes.TrimSpace(tok)) > 0 {
			return errors.New("text follows the end of its Task")
		}
		if r.text != nil {
			*r.text += string(tok)
		}
	}
	return nil
}

// start reads an element that begins. It refuses a root that is not a Task, and a second one; a child
// of the root that is no taskPart, or is there twice; a taskPart's name anywhere else, but
// for the Data of a ComHandler, which the schema has too; and a second Enabled of Settings or of a
// trigger.
func (r *taskAnswer) start(name string) error {
	in, part := strings.Join(r.open, "/"), taskPart(name)
	switch {
	case len(r.open) == 0 && r.began:
		return fmt.Errorf("the element %s follows the end of its Task", name)
	case len(r.open) == 0 && name != "Task":
		return fmt.Errorf("it begins with the element %s, not a Task", name)
	case len(r.open) == 1 && !part:
		return fmt.Errorf("its Task holds the element %s, which the task schema does not have there", name)
	case len(r.open) == 1 && slices.Contains(r.parts, name):
		return fmt.Errorf("its Task holds %s twice", name)
	case len(r.open) > 1 && part && (name != "Data" || in != "Task/Actions/ComHandler"):
		return fmt.Errorf("it holds the element %s in %s, and the task schema has it in Task alone", name, in)
	}
	r.began, r.open, r.text = true, append(r.open, name), nil
	switch {
	case len(r.open) == 2:
		r.parts = append(r.parts, name)
	case len(r.open) == 3 && in == "Task/Triggers":
		r.triggers = append(r.triggers, nil)
	}
	switch {
	case name != "Enabled":
		return nil
	case in == "Task/Settings":
		return r.read(&r.settings, in)
	case len(r.open) == 4 && r.open[1] == "Triggers":
		return r.read(&r.triggers[len(r.triggers)-1], in)
	}
	return nil
}

// read has the text that follows go to enabled, the Enabled of the element in, and refuses a second.
func (r *taskAnswer) read(enabled **string, in string) error {
	if *enabled != nil {
		return fmt.Errorf("it holds Enabled twice in %s", in)
	}
	r.text = new(string)
	*enabled = r.text
	return nil
}

// isOn is an Enabled element of a task's part what, true when there is none.
func isOn(what string, enabled *string) (bool, error) {
	if enabled == nil {
		return true, nil
	}
	on, err := strconv.ParseBool(strings.TrimSpace(*enabled))
	if err != nil {
		return false, fmt.Errorf("the task's %s say Enabled %q, which is not a boolean", what, *enabled)
	}
	return on, nil
}

// expands is whether Task Scheduler expands %name% in a task's element of this name.
func expands(name string) bool {
	return name == "Command" || name == "Arguments" || name == "WorkingDirectory"
}

// percentFree refuses a task whose Command, Arguments or WorkingDirectory hold a %, read from the
// task's XML as Task Scheduler reads it, character references undone; a body that is not XML; and
// a body that declares an encoding other than UTF-8 or UTF-16, which this reading would misread;
// a body whose root element is not a Task; and a body with a DOCTYPE internal subset (noSubset).
func percentFree(body string) error {
	var r taskReader
	if err := walkXML(body, notTaskXML, taskCharset, r.token); err != nil {
		return err
	}
	return r.end()
}

// notTaskXML is what is said of a plan's task that is not XML.
const notTaskXML = "the task's XML could not be read"

// taskCharset is the CharsetReader of a plan's task. encoding/xml asks only of an encoding other than
// UTF-8; the body is Go text, so UTF-8, and with File.UTF16 it is written as the UTF-16 it declares.
func taskCharset(label string, in io.Reader) (io.Reader, error) {
	if !strings.EqualFold(label, "utf-16") {
		return nil, fmt.Errorf("the task declares the encoding %q, and is taken only in UTF-8 or UTF-16", label)
	}
	return in, nil
}

// taskReader is what percentFree has read so far.
type taskReader struct {
	in   int  // how many elements whose text Task Scheduler expands are open
	task bool // the root element, a Task, has begun
}

// token refuses a DOCTYPE internal subset, a root that is not a Task, and a % in the text of an
// element whose text Task Scheduler expands.
func (r *taskReader) token(_ *xml.Decoder, tok xml.Token) error {
	switch tok := tok.(type) {
	case xml.Directive:
		if err := noSubset(tok); err != nil {
			return fmt.Errorf("the task's XML: %w", err)
		}
	case xml.StartElement:
		if !r.task && tok.Name.Local != "Task" {
			return fmt.Errorf("the task's XML begins with a %s element, not a Task", tok.Name.Local)
		}
		r.task = true
		if expands(tok.Name.Local) {
			r.in++
		}
	case xml.EndElement:
		if expands(tok.Name.Local) {
			r.in--
		}
	case xml.CharData:
		if r.in > 0 && bytes.ContainsRune(tok, '%') {
			return fmt.Errorf("the task's command, arguments or working folder %q hold a %%: %w", bytes.TrimSpace(tok), errPercent)
		}
	}
	return nil
}

// end refuses a body that ended with no Task element.
func (r *taskReader) end() error {
	if !r.task {
		return errors.New("the task's XML has no Task element")
	}
	return nil
}

// write writes each file whose bytes on disk differ, through a file beside it renamed over it, and
// says whether it wrote any.
func write(files []File) (bool, error) {
	changed := false
	for _, f := range files {
		want := f.Bytes()
		if have, err := os.ReadFile(f.Path); err == nil && bytes.Equal(have, want) {
			continue
		}
		changed = true
		dir := filepath.Dir(f.Path)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return changed, fmt.Errorf("the folder of %s could not be made: %w", f.Path, err)
		}
		tmp, err := os.CreateTemp(dir, "."+filepath.Base(f.Path)+".*")
		if err != nil {
			return changed, fmt.Errorf("%s could not be written: %w", f.Path, err)
		}
		_, err = tmp.Write(want)
		if err == nil {
			err = tmp.Sync()
		}
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Rename(tmp.Name(), f.Path)
		}
		if err != nil {
			err = fmt.Errorf("%s could not be written: %w", f.Path, err)
			if rerr := os.Remove(tmp.Name()); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
				err = errors.Join(err, fmt.Errorf("its temp file %s is left: %w", tmp.Name(), rerr))
			}
			return changed, err
		}
	}
	return changed, nil
}

// noSubset refuses a directive that holds a [, as a DOCTYPE's internal subset does: encoding/xml
// reads a directive to its end by its quotes, not by its brackets, comments or processing
// instructions, so with one, what it takes for the end can be another place than launchd's or Task
// Scheduler's reader takes, and an element either reads can lie inside what Go passes over.
func noSubset(d xml.Directive) error {
	if bytes.ContainsRune(d, '[') {
		return fmt.Errorf("it declares a DOCTYPE with an internal subset (%q), which the package does not read", bytes.TrimSpace(d))
	}
	return nil
}

// socketFree refuses a socket's path where an entry other than a socket is, read by Lstat so a
// symbolic link there is refused and never followed: systemd and launchd remove what is at the path
// to bind there, as root for a System plan. An empty path, and a path with nothing at it, pass.
func socketFree(path string) error {
	if path == "" {
		return nil
	}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("the socket's path %s could not be read: %w", path, err)
	case info.Mode().Type() != fs.ModeSocket:
		return refuse("the socket's path %s holds %s, not a socket, and the system would remove it to bind there", path, kindOf(info.Mode()))
	}
	return nil
}

// kindOf names the kind of entry a mode is: a regular file, a folder, a symbolic link, or another.
func kindOf(m fs.FileMode) string {
	switch {
	case m.IsRegular():
		return "a regular file"
	case m.IsDir():
		return "a folder"
	case m&fs.ModeSymlink != 0:
		return "a symbolic link"
	}
	return "an entry of the kind " + m.Type().String()
}
