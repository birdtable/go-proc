package service

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/birdtable/go-proc/proc"
)

// errNoMove is Move on Windows.
var errNoMove = fmt.Errorf("the package keeps no file of a task, which Task Scheduler keeps in its own store, so there is no stored file to move from: %w", errors.ErrUnsupported)

// Move has an installed service start its program from another place: it puts to's file in the place
// of from's, and a service that runs then runs again from to. The use is a service whose file starts a
// plain program, or a link to one, and is to start the file inside an app bundle, or the other way
// round. from is what Stored gives and the caller has looked at with Program; to is the same service,
// of the same Name, Scope and one file at the same path, whose text may differ in more than the
// program. moved says whether this call changed what the system holds.
//
// The file is switched by one rename, so there is a whole file of the one name at every moment. A
// service that is not installed or not enabled is left alone, and so is one that is to's already: moved
// is false, with no error. On Linux, when systemd waits for a reload and holds to's program already,
// it reloads and nothing is restarted; a file of to's that systemd refuses is an error. One that is
// stopped stays stopped, and is to's when it next starts; so does, on macOS, one whose program ended by
// itself and that launchd is not to start again: its label is booted out, as Stop leaves it.
//
// These are refused, before anything is written and with no tool run but to ask:
//   - with ErrUsage, two plans that are not of one service, a plan of more than one file or with a
//     socket, on Linux a unit that is no .service, a to whose program Program could not read, and on
//     macOS a to that does not set RunAtLoad or that launchd starts by a schedule, a socket or
//     another event. A service with a socket, one that only its socket starts among them, has what
//     listens for it to take over as well as its program: Install the new plan, which does both;
//   - with ErrUsage on macOS, a to whose program is where macOS runs an app it has translocated, a
//     mount of the kind nullfs that is gone when the app ends. from is not looked at for it, so a
//     service that starts its program there can be moved off it;
//   - a file on disk that is neither from's nor to's;
//   - a to whose program is not there, or is no file that can be run, when Move would start it. launchd
//     takes such a job all the same. For a stopped service it is no error;
//   - a caller that is the service's program, runs beneath it or is in its process group, as Move ends
//     that program.
//
// When the system does not take to, from's file is put back and the service, when it ran, started
// again from it, and the error is returned. That a program started and then failed is not seen.
//
// A Move that is cut short, as by the end of the caller, is finished by the same call made again, and a
// service that ran runs again then. So is one whose ctx ended, and one that is ErrStillHeld. Until it
// is finished a service that ran can be down, on macOS until the next login or boot. Move knows that
// the service ran by a mark, the file .<Name>.moving beside the service's, which it writes first and
// removes last. Stop, Disable and Remove remove it, so a service stopped by them since is not started;
// one stopped since by the system's own tool is. Restart that went through removes it too, and on macOS
// Install and Start. On Linux Restart and Stop have systemd read the file on disk first, and leave the
// mark when it does not; Install and Start there leave a program that runs as it is, from the old place
// too, and so leave the mark. Enable starts nothing and leaves it on both.
//
// On Windows it is an error that matches errors.ErrUnsupported, as Task Scheduler keeps a task in its
// own store. It is ErrAbsent on a system with no tool.
func Move(ctx context.Context, from, to Plan, run Runner) (moved bool, err error) {
	return move(ctx, here(), from, to, run)
}

func move(ctx context.Context, h host, from, to Plan, run Runner) (bool, error) {
	if h.goos == "windows" {
		return false, errNoMove
	}
	if _, err := toolOf(h, from, run, true); err != nil {
		return false, err
	}
	t, err := toolOf(h, to, run, true)
	if err != nil {
		return false, err
	}
	program, err := movable(h, from, to)
	if err != nil {
		return false, err
	}
	m := mover{goos: h.goos, t: t, from: from, to: to, program: program, run: run, table: h.procTable()}
	if there, err := m.look(ctx); err != nil || !there {
		return false, err
	}
	if m.goos == "linux" && m.renamed && !m.marked {
		if there, err := m.thereAlready(ctx); err != nil || there {
			return false, err
		}
	}
	if m.renamed && !m.stale && (!m.marked || m.held) {
		// to's already, but for the mark of a Move cut just before its end.
		return m.marked, dropMark(to)
	}
	if err := m.startable(); err != nil {
		return false, err
	}
	if err := makeLog(to.Log); err != nil {
		return false, err
	}
	if m.live {
		if _, err := write([]File{{Path: markOf(to), Body: "The service " + to.Name + " ran when a move of it began, and is to be started when the move is finished.\n"}}); err != nil {
			return false, err
		}
	}
	if err := m.swap(ctx); err != nil {
		return false, m.back(ctx, err)
	}
	return true, dropMark(to)
}

// mover is one Move, and what it found.
type mover struct {
	goos     string
	t        tool
	from, to Plan
	program  string // to's program
	run      Runner
	table    func() (map[int]proc.Proc, error)

	renamed bool // the file on disk is to's
	marked  bool // the mark of a Move cut short is there
	live    bool // the service runs, or ran when a Move cut short began, so it is to run again
	held    bool // launchd holds the label; false on Linux
	stale   bool // the system holds the service by another file than the one on disk
	pid     int  // the service's program, 0 when none runs
}

// movable is to's program, once from and to are one service whose file Move can switch.
func movable(h host, from, to Plan) (string, error) {
	switch {
	case from.Name != to.Name || from.Scope != to.Scope:
		return "", refuse("the plans are of %s and %s, or of two scopes, and a move is of one service", from.Name, to.Name)
	case len(from.Files) != 1 || len(to.Files) != 1 || from.Socket != "" || to.Socket != "" || onDemand(h.goos, from) || onDemand(h.goos, to):
		return "", refuse("a plan of %s has a socket or more than one file, and a move switches one file and starts again only a program that ran: Install the new plan, which has the system listen for it too", to.Name)
	case from.Files[0].Path != to.Files[0].Path:
		return "", refuse("the plans of %s name two files, %s and %s, and a move switches one", to.Name, from.Files[0].Path, to.Files[0].Path)
	}
	if err := to.hasBody(); err != nil {
		return "", err
	}
	read := plistProgram
	if h.goos == "linux" {
		if !strings.HasSuffix(to.Name, ".service") || filepath.Base(to.Files[0].Path) != to.Name {
			return "", refuse("the plan is %s in %s, and a move is of a service in its own file", to.Name, to.Files[0].Path)
		}
		read = execStart
	}
	argv, err := read(to.Files[0].Body)
	if err != nil {
		return "", refuse("the plan to move %s to: %v", to.Name, err)
	}
	if h.goos == "linux" {
		return argv[0], nil
	}
	keys, err := plistKeys(to.Files[0].Body)
	if err != nil {
		return "", refuse("the plan to move %s to: %v", to.Name, err)
	}
	if keys["RunAtLoad"] != "true" {
		return "", refuse("the plist to move %s to does not set RunAtLoad, so launchd would not run it again", to.Name)
	}
	for _, event := range append(startEvents(), "Sockets") {
		if keys[event] != "" {
			return "", refuse("the plist to move %s to has a %s, and a move is of a service that starts at load alone", to.Name, event)
		}
	}
	return argv[0], h.notTranslocated(argv[0])
}

// notTranslocated refuses a program on a mount of the kind nullfs, by which macOS shows an app it runs
// from a read-only place of its own (App Translocation): the mount is gone once the app ends. Of a
// program that is not there it asks the nearest folder that is.
func (h host) notTranslocated(program string) error {
	kindAt := mountKind
	if testing.Testing() && h.mountKind != nil {
		kindAt = h.mountKind
	}
	at := program
	kind, err := kindAt(at)
	for errors.Is(err, fs.ErrNotExist) && at != filepath.Dir(at) {
		at = filepath.Dir(at)
		kind, err = kindAt(at)
	}
	if err != nil {
		return fmt.Errorf("the file system of %s could not be read: %w", program, err)
	}
	if kind == "nullfs" {
		return refuse("the program %s is where macOS runs an app it has translocated, which is gone once the app ends: move the app to a folder of its own with Finder, open it from there, and try again", program)
	}
	return nil
}

// look reads what is on disk and what the system holds, and is false for a service that is to be left
// alone: one not installed or not enabled.
func (m *mover) look(ctx context.Context) (bool, error) {
	path := m.to.Files[0].Path
	disk, err := os.ReadFile(path) //nolint:gosec // G304: the path is the plan's file, which Plan.check has held to an absolute, clean path in one of the scope's folders
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("the file %s could not be read: %w", path, err)
	}
	m.renamed = bytes.Equal(disk, m.to.Files[0].Bytes())
	if !m.renamed && !bytes.Equal(disk, m.from.Files[0].Bytes()) {
		return false, fmt.Errorf("the file %s is neither of the two plans', so it was changed since it was read, and nothing was written: read it again with Stored", path)
	}
	if err := m.from.hasBody(); err != nil {
		return false, err
	}
	if m.marked, err = hasMark(m.to); err != nil {
		return false, err
	}
	var enabled bool
	if m.goos == "linux" {
		enabled, err = m.lookSystemd(ctx)
	} else {
		enabled, err = m.lookLaunchd(ctx, string(disk))
	}
	m.live = m.live || m.marked
	return enabled, err
}

// lookSystemd reads the unit's properties as they are, as a unit whose file systemd refused is still
// one a Move cut short is to put right.
func (m *mover) lookSystemd(ctx context.Context) (bool, error) {
	props, err := propsOf(ctx, tool{query: m.t.moving}, m.run)
	if err != nil {
		return false, err
	}
	if props["LoadState"] == "masked" || props["UnitFileState"] != "enabled" {
		return false, nil
	}
	if reread := props["NeedDaemonReload"]; reread != "yes" && reread != "no" {
		return false, fmt.Errorf("systemctl show gave a NeedDaemonReload that is neither yes nor no: %q", reread)
	}
	m.live, m.stale = runs(props), props["NeedDaemonReload"] == "yes"
	if m.pid, err = strconv.Atoi(props["MainPID"]); err != nil || m.pid < 0 {
		return false, fmt.Errorf("systemctl show gave a MainPID that is no process id: %q", props["MainPID"])
	}
	return true, nil
}

// thereAlready is whether systemd holds the unit with to's program, once it has read the file on disk,
// and fails unless it took that file. From systemd 255 a unit's NeedDaemonReload is yes too while the
// enable of any other unit waits for a reload, so a yes alone does not say that the service runs from
// another place.
func (m *mover) thereAlready(ctx context.Context) (bool, error) {
	if m.stale {
		out, _, err := ran(ctx, m.run, m.t.holds, 0)
		if err != nil || !strings.HasPrefix(string(out), "ExecStart={ path="+m.program+" ; argv[]=") {
			return false, err
		}
		if err := must(ctx, m.run, m.t.reload); err != nil {
			return false, err
		}
	}
	return true, m.taken(ctx, m.to)
}

// lookLaunchd reads what launchd holds of the label. The service runs when it has a program, and when
// launchd is to start it again by the KeepAlive of the plist on disk.
func (m *mover) lookLaunchd(ctx context.Context, disk string) (bool, error) {
	there := m.from
	if m.renamed {
		there = m.to
	}
	now, err := statesOf(ctx, m.goos, m.t, there, m.run)
	if err != nil || !now[0].Installed || !now[0].Enabled {
		return false, err
	}
	out, code, err := ran(ctx, m.run, m.t.query, 113) // a label the session does not hold
	if err != nil || code != 0 {
		return err == nil, err
	}
	d, err := readLaunchd(out)
	if err != nil {
		return false, err
	}
	if d.Phase == PhaseUnknown {
		return false, fmt.Errorf("launchctl print gave no state for %s, so whether it runs is not known, and nothing was written", m.to.Name)
	}
	keys, err := plistKeys(disk)
	if err != nil {
		return false, fmt.Errorf("the plist %s on disk: %w", m.to.Files[0].Path, err)
	}
	again := keys["KeepAlive"] == "true" || keys["KeepAlive"] == "dict" && d.Phase == PhaseFailed
	m.held, m.pid, m.live = true, d.PID, d.Phase == PhaseRunning || again
	// A print with no program, or one on two lines, does not say which it holds, and is left.
	if held := launchdKeys(out)["program"]; m.renamed && held != "" && !strings.ContainsFunc(m.program, unicode.IsControl) {
		m.stale = held != m.program
	}
	return true, nil
}

// startable refuses a Move that would start a program that is not there, or end its own caller.
func (m *mover) startable() error {
	if !m.live {
		return nil
	}
	info, err := os.Stat(m.program)
	switch {
	case err != nil:
		return fmt.Errorf("the program to move %s to could not be found, and nothing was written: %w", m.to.Name, err)
	case !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0:
		return fmt.Errorf("the program to move %s to, %s, is no file that can be run, and nothing was written", m.to.Name, m.program)
	}
	if m.pid == 0 {
		return nil
	}
	procs, err := m.table()
	if err != nil {
		return fmt.Errorf("whether the caller runs beneath %s could not be read, and nothing was written: %w", m.to.Name, err)
	}
	if endsWith(procs, os.Getpid(), m.pid) {
		return fmt.Errorf("the caller is the program of %s (pid %d), runs beneath it or is in its process group, and a move ends that program: nothing was written; move it from a process outside the service", m.to.Name, m.pid)
	}
	return nil
}

// endsWith is whether the process self is pid, runs beneath it or is in its process group, so that an
// end of pid's service ends self too.
func endsWith(procs map[int]proc.Proc, self, pid int) bool {
	if group := procs[self].Group; group != 0 && group == procs[pid].Group {
		return true
	}
	// A parent's pid can be given to a later process, so a chain of parents can be a ring.
	for at, n := self, 0; at > 0 && n <= len(procs); at, n = procs[at].PPID, n+1 {
		if at == pid {
			return true
		}
	}
	return false
}

// swap puts to's file on disk, has the system take it, and run it when the service is live, and fails
// unless the system then answers that the service is installed and enabled. On macOS the bootout comes
// first, so a swap cut short leaves no label held by another plist than the one on disk.
func (m *mover) swap(ctx context.Context) error {
	if m.held {
		if err := bootout(ctx, m.t, m.to.Name, m.t.remove, m.run); err != nil {
			return err
		}
	}
	if _, err := write(m.to.Files); err != nil {
		return err
	}
	m.renamed = true
	if err := m.load(ctx); err != nil {
		return err
	}
	return m.taken(ctx, m.to)
}

// taken fails unless the system answers that the service is installed and enabled by p's file. Of one
// that is to run launchd must hold the label, as Install asks: the plist on disk does not say that.
func (m *mover) taken(ctx context.Context, p Plan) error {
	if m.live {
		return confirmInstalled(ctx, m.goos, m.t, p, m.run)
	}
	now, err := statesOf(ctx, m.goos, m.t, p, m.run)
	if err != nil {
		return err
	}
	return confirm(m.t, p, now, false)
}

// load has the system take the file on disk, and run it when the service is live.
func (m *mover) load(ctx context.Context) error {
	switch {
	case m.goos == "linux" && m.live:
		return mustAll(ctx, m.run, m.t.reload, m.t.restart)
	case m.goos == "linux":
		return must(ctx, m.run, m.t.reload)
	case m.live:
		return bootstrap(ctx, m.t, m.to.Name, m.renamed, m.run)
	}
	return nil
}

// back puts from's file back after a swap that failed with cause, has the system take it again, and
// gives cause. It leaves the move as it is, for the same call to finish, when ctx has ended or when
// launchd still ends the program, as neither file can be loaded then.
func (m *mover) back(ctx context.Context, cause error) error {
	if ctx.Err() != nil || errors.Is(cause, errStillHeld) {
		return fmt.Errorf("the move of %s was cut short, and the same call finishes it: %w", m.to.Name, cause)
	}
	if m.renamed {
		if _, err := write(m.from.Files); err != nil {
			return errors.Join(cause, fmt.Errorf("the file before the move could not be put back: %w", err))
		}
	}
	if m.renamed || m.goos == "darwin" {
		err := m.load(ctx)
		if err == nil && m.live {
			err = m.taken(ctx, m.from)
		}
		if err != nil {
			return errors.Join(cause, fmt.Errorf("the service was not started again from the file before the move: %w", err))
		}
	}
	return errors.Join(cause, dropMark(m.to))
}

// markOf is the file that says that a Move of the plan's service began while it ran. Its name ends in
// neither .plist nor the suffix of a unit, so neither launchd nor systemd reads it.
func markOf(p Plan) string {
	return filepath.Join(filepath.Dir(p.Files[0].Path), "."+p.Name+".moving")
}

// hasMark is whether the mark of a Move cut short is there.
func hasMark(p Plan) (bool, error) {
	if len(p.Files) == 0 {
		return false, nil
	}
	_, err := os.Lstat(markOf(p))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("whether a move of %s was cut short could not be read: %w", p.Name, err)
	}
	return err == nil, nil
}

// reread has systemd read the unit's file again when the mark of a Move cut short is there. A cut before
// the Move's own reload leaves systemd with the file from before it, by which a restart or a start runs
// the program of the old place.
func reread(ctx context.Context, t tool, p Plan, run Runner) error {
	marked, err := hasMark(p)
	if err != nil || !marked {
		return err
	}
	return must(ctx, run, t.reload)
}

// dropMark removes the mark of a Move cut short, when there is one, so that no later Move starts the
// service for it.
func dropMark(p Plan) error {
	if len(p.Files) == 0 || p.Files[0].Path == "" {
		return nil // a task of Windows', which Move refuses
	}
	if err := os.Remove(markOf(p)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the mark of a move of %s that was cut short could not be removed: %w", p.Name, err)
	}
	return nil
}

// startedAnew is dropMark after an Install or a Start that went through, on macOS, where a swap cut
// short leaves no job held from before the move. On Linux each leaves a program that runs as it is,
// which can be the one from before it with systemd's reload done, and the mark alone still says so.
func startedAnew(goos string, p Plan) error {
	if goos != "darwin" {
		return nil
	}
	return dropMark(p)
}

// plistKeys is each key of a plist's top dict with the name of its value's element, as true or array,
// and an error for a key given twice.
func plistKeys(body string) (map[string]string, error) {
	r := keyReader{keys: map[string]string{}}
	err := walkPlist(body, &r.open, r.start)
	return r.keys, err
}

// keyReader is what plistKeys has read so far.
type keyReader struct {
	open []string // the names of the elements open, below the top dict's
	key  string   // the last key of the top dict, whose value is next
	keys map[string]string
}

// start reads an element that begins: one in the top dict whole, as a key or a value, and any other
// as one more open.
func (r *keyReader) start(d *xml.Decoder, tok xml.StartElement) error {
	if len(r.open) != 2 || r.open[0] != "plist" || r.open[1] != "dict" {
		r.open = append(r.open, tok.Name.Local)
		return nil
	}
	if tok.Name.Local != "key" {
		r.keys[r.key] = tok.Name.Local
		if err := d.Skip(); err != nil {
			return fmt.Errorf("it could not be read as XML: %w", err)
		}
		return nil
	}
	r.key = ""
	if err := d.DecodeElement(&r.key, &tok); err != nil {
		return fmt.Errorf("it could not be read as XML: %w", err)
	}
	if _, twice := r.keys[r.key]; twice {
		return fmt.Errorf("its top dict has two of the key %s", r.key)
	}
	return nil
}
