package service

import (
	"encoding/xml"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// tool is the argv of each step on one system. reload is empty where the tool reads its files
// when it is told to install, and stop where removing a unit also stops it. On macOS session is the
// login session launchctl addresses, and removeFile boots out the Label the plist on disk holds.
// restart is the whole restart on Linux, and its first step elsewhere: kickstart -k on macOS, and
// schtasks /end on Windows, each followed by start. halt is Stop's: on Linux it stops the plan's
// socket units with its unit, as start starts them with it, and a timer's service with the timer
// (timerService); on macOS it boots out the label; and on Windows it ends the task. detail is empty where Detail asks as query does.
// On Linux links is the folder systemctl enable makes its links in, install enables the plan's
// socket units with its unit, enable is install without its start, and also is each socket unit's
// own stop, remove and query. On macOS disabled prints launchd's list of disabled labels in the
// session's domain (onDisabledList). orphan is, for a plan whose unit is <stem>.service and that names no
// <stem>.socket, that socket unit's own stop, remove and query, and nil otherwise; folders are the
// scope's folders, where its file may be (dropOrphan). waits is how a bootout waits (bootout).
// moving is what Move asks of a unit on Linux: detail's properties that it reads, and whether systemd
// has yet to read the unit's file as it is on disk; holds asks for the command it holds, by itself, as
// an argument may have a newline in it and so print as a line of another property.
// onDemand is whether the plan is of a service that only its socket starts (the function onDemand). On
// Linux install and enable then name its socket unit alone, and off, empty for any other plan, takes
// away the links a plan that started the service at login or boot had systemctl enable make: a service
// with such a link starts there, whatever its file says since.
type tool struct {
	reload, install, stop, remove, removeFile, query []string
	enable, start, restart, halt, detail, disabled   []string
	moving, holds, off                               []string
	session, links                                   string
	folders                                          []string
	also                                             []tool
	orphan                                           *tool
	waits                                            waits
	onDemand                                         bool
}

// enabledAs is the UnitFileState systemd gives the tool's unit once it is installed: static for a
// service that only its socket starts, whose file names nothing to enable it by, where enabled is the
// answer of a link that is left and would start it; and enabled for any other.
func (t tool) enabledAs() string {
	if t.onDemand {
		return "static"
	}
	return "enabled"
}

// unitOf is the unit a tool on Linux drops: the plan's, or a socket unit's in tool.also and tool.orphan.
func unitOf(t tool) string { return t.remove[len(t.remove)-1] }

// orphanOf is the socket unit <stem>.socket of a plan whose unit is <stem>.service, when the plan's
// files name no unit of that name, and "" otherwise: the unit an earlier plan of the same
// Description wrote for its socket. systemd starts the service of a socket unit's own stem on a
// connection when the socket unit names no Service=, so the name is the service's alone.
func orphanOf(p Plan, sockets []string) string {
	stem, ok := strings.CutSuffix(p.Name, ".service")
	if !ok || slices.Contains(sockets, stem+".socket") {
		return ""
	}
	return stem + ".socket"
}

// socketUnits are the plan's files on Linux that are socket units (a name ending .socket) other than
// its unit, which Plan.check has held to names the package takes.
func socketUnits(p Plan) []string {
	var units []string
	for _, f := range p.Files {
		if u := filepath.Base(f.Path); strings.HasSuffix(u, ".socket") && u != p.Name && !slices.Contains(units, u) {
			units = append(units, u)
		}
	}
	return units
}

// timerService is, for a plan whose unit is <stem>.timer and whose files hold <stem>.service, that
// service, the one systemd runs for the timer when it names no Unit=; stopping a timer leaves a run
// of it in flight to its end. It is nil for any other plan.
func timerService(p Plan) []string {
	stem, ok := strings.CutSuffix(p.Name, ".timer")
	if !ok || !slices.ContainsFunc(p.Files, func(f File) bool { return filepath.Base(f.Path) == stem+".service" }) {
		return nil
	}
	return []string{stem + ".service"}
}

// toolFor is the argv of each step for a checked plan on linux, darwin or windows, with uid the
// account launchctl addresses its login session by, and folders the plan's scope's folders. A
// System plan is systemd's system manager and launchd's system domain; on Windows its argv is a
// User plan's, run elevated.
func toolFor(goos string, uid int, p Plan, folders []string) tool {
	switch goos {
	case "linux":
		ctl := []string{systemctl, "--user"}
		if p.Scope == System {
			ctl = ctl[:1]
		}
		of := func(args ...string) []string { return append(slices.Clip(ctl), args...) }
		sockets := socketUnits(p)
		socket := func(u string) tool {
			return tool{
				stop:   of("stop", u),
				remove: of("disable", u),
				query:  of("show", "-p", "LoadState,UnitFileState,ActiveState", u),
				detail: of("show", "-p", "LoadState,UnitFileState,ActiveState,Result", u),
			}
		}
		var also []tool
		for _, u := range sockets {
			also = append(also, socket(u))
		}
		var orphan *tool
		if u := orphanOf(p, sockets); u != "" {
			o := socket(u)
			orphan = &o
		}
		demand, enabled, off := onDemand(goos, p), append([]string{p.Name}, sockets...), []string(nil)
		if demand {
			enabled, off = sockets, of("disable", p.Name)
		}
		return tool{
			onDemand: demand,
			also:     also,
			orphan:   orphan,
			folders:  folders,
			reload:   of("daemon-reload"),
			off:      off,
			install:  of(append([]string{"enable", "--now"}, enabled...)...),
			enable:   of(append([]string{"enable"}, enabled...)...),
			stop:     of("stop", p.Name),
			remove:   of("disable", p.Name),
			query:    of("show", "-p", "LoadState,UnitFileState,ActiveState", p.Name),
			start:    of(append([]string{"start"}, append(slices.Clone(sockets), p.Name)...)...),
			restart:  of("restart", p.Name),
			halt:     of(append([]string{"stop"}, append(slices.Clone(sockets), append([]string{p.Name}, timerService(p)...)...)...)...),
			detail:   of("show", "-p", "LoadState,UnitFileState,ActiveState,SubState,Result,MainPID,FragmentPath", p.Name),
			moving:   of("show", "-p", "LoadState,UnitFileState,ActiveState,MainPID,NeedDaemonReload", p.Name),
			holds:    of("show", "-p", "ExecStart", p.Name),
			links:    folders[0],
		}
	case "darwin":
		session := "gui/" + strconv.Itoa(uid)
		if p.Scope == System {
			session = "system"
		}
		return tool{
			install:    []string{launchctl, "bootstrap", session, p.Files[0].Path},
			remove:     []string{launchctl, "bootout", session + "/" + p.Name},
			removeFile: []string{launchctl, "bootout", session, p.Files[0].Path},
			query:      []string{launchctl, "print", session + "/" + p.Name},
			start:      []string{launchctl, "kickstart", session + "/" + p.Name},
			restart:    []string{launchctl, "kickstart", "-k", session + "/" + p.Name},
			halt:       []string{launchctl, "bootout", session + "/" + p.Name},
			disabled:   []string{launchctl, "print-disabled", session},
			session:    session,
			onDemand:   onDemand(goos, p),
		}
	case "windows":
		// install is createArgv, with the path of the XML Install writes for it.
		return tool{
			remove:  []string{schtasks, "/delete", "/tn", p.Name, "/f"},
			query:   []string{schtasks, "/query", "/tn", p.Name, "/xml"},
			start:   []string{schtasks, "/run", "/tn", p.Name},
			restart: []string{schtasks, "/end", "/tn", p.Name},
			halt:    []string{schtasks, "/end", "/tn", p.Name},
		}
	}
	return tool{}
}

// createArgv is schtasks' argv to take the task name from the XML at path, in place of one it holds.
func createArgv(name, path string) []string {
	return []string{schtasks, "/create", "/tn", name, "/xml", path, "/f"}
}

// Quote is s as one argument in a body for goos: in a systemd unit's command line on Linux, in a
// plist's <string> on macOS, and in a task's <Arguments> on Windows, as a program reads its command
// line there. On another system s is given back as it is.
//
// On Linux % and $ are doubled, since systemd reads them as a specifier and a variable inside
// quotes too; a line end is written as \n or \r, since systemd ends a unit's line at either; and a
// NUL has no form there, so Install refuses a Linux file that holds one. On Windows a % is left as it
// is, and Install refuses a task whose arguments hold one (ErrPercent): Task Scheduler expands it,
// and gives no way to keep it as it is.
func Quote(goos, s string) string {
	switch goos {
	case "linux":
		s = strings.NewReplacer("%", "%%", "$", "$$").Replace(s)
		if s != "" && !strings.ContainsAny(s, " \t\n\r\"'\\;") {
			return s
		}
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`).Replace(s) + `"`
	case "darwin":
		return xmlText(s)
	case "windows":
		return xmlText(windowsArg(s))
	}
	return s
}

// windowsArg is s as one argument of a command line that CommandLineToArgvW and the C runtime
// read back as s: quoted when it is empty or holds a space, a tab or a quote, each quote after
// a backslash, and the backslashes before a quote or the closing quote doubled.
func windowsArg(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n\v\"") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for _, r := range s {
		switch r {
		case '\\':
			slashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, slashes+1))
			slashes = 0
		default:
			slashes = 0
		}
		b.WriteRune(r)
	}
	b.WriteString(strings.Repeat(`\`, slashes))
	b.WriteByte('"')
	return b.String()
}

// xmlText is s as XML character data.
func xmlText(s string) string {
	var b strings.Builder
	if err := xml.EscapeText(&b, []byte(s)); err != nil {
		return "" // a strings.Builder's Write returns no error, so EscapeText returns none
	}
	return b.String()
}
