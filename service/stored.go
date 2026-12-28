package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Stored is the plan of the unit name as this system has it stored, for a caller that holds no
// Description of it. The name is in the form Description.Name takes; Plan.Name is what the system
// calls the unit (name.service on Linux), and the first of Plan.Files is its file here, in the folder
// a Description's plan is written to, its Body the bytes on disk. On Linux the file name.socket of
// that folder is the second, when it is there, so Stop ends the socket too.
//
// With no file there it is a plan all the same, its first Body empty, as a label launchd holds after
// Disable has no plist, and each call takes it but Install and Enable, and Disable on Windows, which
// makes the task again from its XML: these refuse it with ErrUsage, and nothing is written or run. On
// Windows the package keeps no file of a task, so the plan is always such a one, with an empty Path.
// On Linux, with the service's file gone, Remove does not know the enable links its [Install] section
// named, and leaves any that are there.
//
// With no file there the plan names whatever unit the system holds by that name, a distribution's
// too, so a caller that means its own alone looks at Files[0].Body before a call that changes it. Of a
// socket unit with no service file that Body is empty whoever's it is, so look at Files[1].Body, which
// says whose socket it is: an empty one is a mask, a link to /dev/null, and Files[1] is missing where
// the file went after Units listed it. The plan names name.service all the same, wherever systemd finds
// it: where systemctl edit --full made the socket unit from a distribution's, Stop and Remove end the
// distribution's service too, and Remove disables it.
//
// On Linux a timer has a unit of its own, name.timer, which is not in the plan: Stop leaves it to start
// the service again and Remove leaves it enabled, so take it away first.
//
// A file that can't be read is an error, never no file, and so is a plist whose Label is another name,
// and on Linux a file that holds a NUL, or a carriage return with no newline after it, where systemd
// ends the line: no call takes a plan with such a file, and the error says which byte it is.
//
// Log and Socket are left empty, as a stored file does not say which of its paths they were: Install
// of a stored plan makes no log owner-only and checks nothing at a socket's path, so Install a
// Description's plan where they matter.
//
// A name the package does not take, a scope that is neither, and on Windows a System unit when the
// caller is not elevated are refused with ErrUsage. It is ErrAbsent on a system with no tool.
func Stored(name string, s Scope) (Plan, error) {
	return stored(here(), name, s)
}

// Units is the names of the units of scope s that start with prefix, sorted, in the form Stored and
// Description.Name take. An empty prefix is refused with ErrUsage, as the folder holds other
// programs' units and a name may go straight into Remove. So are a nil run and what Stored refuses of
// a scope. A name Stored refuses (one with a capital or an @, or too long) is left out.
//
// On Linux and macOS it is the .service and .socket, or the .plist, files of the one folder a
// Description's plan is written to, and no program runs. A folder that is not there gives none, and one
// that can't be read is an error. A file is listed by its name alone, and Stored refuses a plist whose
// Label is another and a unit file systemd would misread. A masked socket unit with no service file is
// not listed, as Remove would unmask it.
//
// So a name on Linux stands for name.service, for name.socket, or for both. Of a socket unit with no
// service file, Stored gives the plan with Files[0].Body empty and the socket unit second: Stop and
// Remove end and remove the socket, and Query reads not installed. A socket listed may be one in use,
// which starts name@.service (Accept=yes) or another service it names (Service=), so a caller removes
// only the names it knows as its own. Stored says where to look for whose it is.
//
// On Windows it is the tasks in Task Scheduler's root folder that schtasks lists to the caller, read by
// their place in its CSV and not by a word. Task Scheduler has no folder of a user's own, so either
// scope lists the user's tasks and the computer's. A listing with no task in it, or with a row of
// another form, is an error.
func Units(ctx context.Context, prefix string, s Scope, run Runner) ([]string, error) {
	return units(ctx, here(), prefix, s, run)
}

func stored(h host, name string, s Scope) (Plan, error) {
	folders, err := h.stores(s)
	if err != nil {
		return Plan{}, err
	}
	unit, err := h.unitOf(name)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{Name: unit, Scope: s}
	switch h.goos {
	case "windows":
		p.Files = []File{{UTF16: true}}
		return p, nil
	case "darwin":
		p.Files = []File{{Path: filepath.Join(folders[0], name+".plist")}}
		body, err := samePlist(p)
		if err != nil {
			return Plan{}, err
		}
		p.Files[0].Body = string(body)
		return p, nil
	}
	service, _, err := unitAt(filepath.Join(folders[0], p.Name))
	if err != nil {
		return Plan{}, err
	}
	p.Files = []File{service}
	socket, there, err := unitAt(filepath.Join(folders[0], name+".socket"))
	if err != nil {
		return Plan{}, err
	}
	if there {
		p.Files = append(p.Files, socket)
	}
	return p, nil
}

func units(ctx context.Context, h host, prefix string, s Scope, run Runner) ([]string, error) {
	folders, err := h.stores(s)
	if err != nil {
		return nil, err
	}
	if run == nil {
		return nil, refuse("the runner is nil, so no tool can be run")
	}
	if prefix == "" {
		return nil, refuse("the prefix is empty, which would list the units of every program")
	}
	var all, sockets []string
	switch h.goos {
	case "windows":
		all, err = rootTasks(ctx, run)
	case "darwin":
		all, err = unitFiles(folders[0], ".plist")
	default:
		if all, err = unitFiles(folders[0], ".service"); err == nil {
			sockets, err = unitFiles(folders[0], ".socket")
		}
	}
	if err != nil {
		return nil, err
	}
	other := func(n string) bool {
		_, err := h.unitOf(n)
		return err != nil || !strings.HasPrefix(n, prefix)
	}
	names := slices.DeleteFunc(all, other)
	for _, n := range slices.DeleteFunc(sockets, other) {
		if !slices.Contains(names, n) && !masked(filepath.Join(folders[0], n+".socket")) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil // a task has a row for each of its triggers
}

// masked is whether the unit file at path is there and empty, as Stored reads it.
func masked(path string) bool {
	f, there, err := unitAt(path)
	return err == nil && there && f.Body == ""
}

// unitOf is what the system calls the unit name. It refuses a name the package does not take, and one
// that is too long once .service is on it.
func (h host) unitOf(name string) (string, error) {
	unit := name
	if h.goos == "linux" {
		unit += ".service"
	}
	// The bare name too: "app." is refused, and app..service would pass.
	if err := checkName(name); err != nil {
		return "", err
	}
	return unit, checkName(unit)
}

// stores is the folders of scope s for a call that changes nothing, and errAbsent on a system with
// no tool.
func (h host) stores(s Scope) ([]string, error) {
	if managerOf(h.goos) == ManagerNone {
		return nil, errAbsent
	}
	if h.err != nil {
		return nil, h.err
	}
	return h.scope(s, false)
}

// unitAt is the unit file at path and whether it is there: its Body is empty when it is not.
func unitAt(path string) (File, bool, error) {
	body, err := os.ReadFile(path) //nolint:gosec // G304: the path is a name checkName took, in the scope's own folder
	if errors.Is(err, fs.ErrNotExist) {
		return File{Path: path}, false, nil
	}
	if err != nil {
		return File{}, false, fmt.Errorf("the unit file %s could not be read: %w", path, err)
	}
	if cut := cutLine(body); cut != "" {
		return File{}, false, fmt.Errorf("the unit file %s holds %s, so no call takes a plan with it: mend the file, or remove it", path, cut)
	}
	return File{Path: path, Body: string(body)}, true, nil
}

// unitFiles is the names of the files in folder that end in suffix, with it cut off.
func unitFiles(folder, suffix string) ([]string, error) {
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the folder of units %s could not be read: %w", folder, err)
	}
	var names []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), suffix); ok && !e.IsDir() {
			names = append(names, name)
		}
	}
	return names, nil
}

// rootTasks is the tasks in Task Scheduler's root folder, one for each row schtasks prints of them. A
// row's first field is the task's path in quotes ("\app", or "\folder\app" for one in a folder), and
// a line that starts with no quote is text in the display language.
func rootTasks(ctx context.Context, run Runner) ([]string, error) {
	argv := []string{schtasks, "/query", "/fo", "csv", "/nh"}
	out, _, err := ran(ctx, run, argv, 0)
	if err != nil {
		return nil, err
	}
	var names []string
	rows := 0
	for line := range strings.Lines(string(out)) {
		row, ok := strings.CutPrefix(line, `"`)
		if !ok {
			continue
		}
		rows++
		task, _, ended := strings.Cut(row, `",`)
		name, rooted := strings.CutPrefix(task, `\`)
		if !ended || !rooted {
			return nil, fmt.Errorf("%s printed a row that does not start with a task's path: %q", strings.Join(argv, " "), strings.TrimSpace(line))
		}
		if !strings.Contains(name, `\`) {
			names = append(names, name)
		}
	}
	if rows == 0 {
		return nil, fmt.Errorf("%s exited 0 and listed no task: %q", strings.Join(argv, " "), strings.TrimSpace(string(out)))
	}
	return names, nil
}

// hasBody refuses a plan with a file that holds nothing, as Stored gives one for a unit with no file:
// the tool would be given a unit with no program.
func (p Plan) hasBody() error {
	for _, f := range p.Files {
		if f.Body == "" {
			return refuse("the plan of %s holds no program: its file %q is empty, as Stored gives it for a unit with no file here", p.Name, f.Path)
		}
	}
	return nil
}
