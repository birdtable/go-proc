package service

import (
	"cmp"
	"io"
	"net/netip"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coreos/go-systemd/v22/unit"
)

// A Description is one program to keep as a service, said once for every system; Plan renders it
// as this system's unit, plist or task.
type Description struct {
	// Name is the plan's name (Plan.Name) on macOS and Windows; on Linux the unit is Name.service.
	Name string
	// Title is the text the system shows for the service, in place of its name or beside it. On Linux
	// it is the unit's Description=, which systemctl status and the journal show, and a socket unit
	// gets none. On Windows it is the task's RegistrationInfo/Description, which Task Scheduler shows.
	// launchd has no key for it, so macOS shows it nowhere, and the plist is the same with and without
	// it. Empty writes nothing.
	//
	// It is one line of text. Refused on every system, macOS too: a control character, a line end and a
	// tab among them; text that is not UTF-8, or that holds a Unicode noncharacter, as U+FFFF;
	// whitespace at its start or end; a backslash at its end; $(@ anywhere, which Task Scheduler reads
	// as the start of a text in a DLL; and one of more than 2035 bytes, each % counted twice, as Program
	// reads no longer line of a unit.
	//
	// Install of a service whose Title alone changed restarts nothing: on Linux the unit's file is
	// written and systemd reads it again, on Windows the task is registered again, and in both the
	// program that runs goes on; on macOS the plist is unchanged, so nothing is done.
	Title string
	// Scope is whose unit it is, as Plan.Scope.
	Scope Scope
	// Argv is the program, an absolute path, and its arguments, each passed as it is.
	Argv []string
	// Dir is the folder the program runs in, an absolute path (systemd's and launchd's
	// WorkingDirectory, and the task's). Empty leaves it to the system.
	Dir string
	// Log is the file the program's output and errors are appended to, an absolute path (systemd's
	// StandardOutput= and StandardError=, each append:, and launchd's StandardOutPath and
	// StandardErrorPath), as Plan.Log. Task Scheduler keeps no output of a task, so on Windows a
	// Description with Log is refused.
	Log string
	// Env is NAME=value pairs added to the program's environment, each NAME a letter or '_' and
	// then letters, digits and '_'. Task Scheduler gives a task no environment of its own, so on
	// Windows a Description with Env is refused.
	Env []string
	// Restart is when the system runs the program again after it ends. On Windows RestartOnFailure
	// runs again only a program that could not be started, and none that ended.
	Restart Policy
	// RestartDelay is how long the system holds back a run it starts again by itself: systemd's
	// RestartSec, counted from the program's end, and launchd's ThrottleInterval, the least time between
	// two starts. A Start after a Stop does not wait for it: on macOS as measured (Start), and on Linux
	// as systemd.service(5) has it, where it is the sleep before a restart that Restart= configures.
	// Restart on macOS waits for what is left of it.
	// It is a whole number of seconds, at least one. Zero writes no key, so
	// the system's own holds. It is refused with RestartNever, where the program is not run again,
	// and on Windows, where the package's task is tried again a minute apart.
	RestartDelay time.Duration
	// OneShot: the program runs to its end each time it is started (systemd's Type=oneshot), and
	// a start does not count it as running until then. It is refused with RestartAlways.
	OneShot bool
	// Priority is how the system schedules the program against the others it runs. PriorityDefault,
	// the zero value, writes no key, so the system's own holds. On macOS it is the plist's
	// ProcessType, on Linux the unit's Nice=, CPUWeight= and IOWeight=, and on Windows the task's
	// Settings/Priority, as each value says. A value that is none of the three is refused.
	Priority Priority
	// Account is who the program runs as: an account name on Linux and macOS, and on Windows an
	// account or a SID, the service SIDs S-1-5-18 (SYSTEM), S-1-5-19 and S-1-5-20 as service
	// accounts and any other with no password, as a task that runs whether or not one is logged
	// on. Empty is the caller for a User plan, and root or SYSTEM for a System plan; a User plan
	// that names one is refused, as only the computer's manager runs a program as someone else.
	Account string
	// Sockets is the stream socket the system listens on for the program: it holds it while the
	// program is not running, starts the program on a connection, and hands it the socket at its
	// start. It is a Unix socket's absolute path in its clean form, made by the system with mode
	// 0600, so the manager's account's alone (root's for a System plan), or a TCP address, an IP
	// address and a port (127.0.0.1:8080, [::1]:8080). The program reads it as the socket named
	// Name, as github.com/birdtable/go-socket/listen's Activated(Name) does. On Linux it is a unit
	// Name.socket beside Name.service (ListenStream=, FileDescriptorName=Name), wanted by
	// sockets.target and named in the service's Sockets=; on macOS the plist's Sockets, keyed Name.
	// A Description takes one socket, and a second is refused; so are a host name, a port of 0, an
	// address with a zone, and a path longer than the system's socket address holds (107 bytes on
	// Linux, 103 on macOS). Task Scheduler holds no socket for a task, so on Windows a Description
	// with Sockets is refused.
	//
	// A path's folder is to be the owner's alone, as a log's is: the 0600 says who may connect, but
	// in a folder another account can write, that account can remove the socket and listen at its
	// path, so it does not say who answers. The system removes what is at the path to bind there, so
	// Install refuses a path where something other than a socket is (Plan.Socket).
	Sockets []string
	// OnDemand has a connection to the socket in Sockets start the program, and nothing else: no login,
	// no boot and no Install. Install has the system listen; the first connection starts the program,
	// and once it has ended the next one starts it again. It needs one socket in Sockets and
	// RestartNever, and is refused without either: launchd starts a job with a restart policy when it
	// takes the plist, and a Description is the same service on each system. On Linux the unit
	// Name.service has no [Install] section and only Name.socket is enabled, so systemctl reads the
	// service as static; on macOS the plist has neither RunAtLoad nor KeepAlive. On Windows it is refused,
	// as Sockets is: there a caller that gets no answer calls Start, and connects again.
	//
	// The calls read this from the plan's files and not from a field of Plan, so a plan of Stored is
	// taken as the Description's is. Detail tells a service that waits for a connection (PhaseWaiting)
	// from one Stop took down, for which nothing listens (PhaseStopped). Install of the same plan after a
	// Stop has it wait again, and Start runs its program now.
	OnDemand bool
}

// A socket is a Description's socket as parsed: a Unix socket's path, or a TCP address.
type socket struct {
	path string
	addr netip.AddrPort
}

// parseSocket is s as a socket on goos, or its refusal: a path that is not in its clean form or is
// longer than goos's socket address holds (sun_path less the NUL that ends it), and an address that
// is not an IP address and a port, whose port is 0, or whose address has a zone, which systemd would
// read as a specifier.
func parseSocket(goos, s string) (socket, error) {
	if strings.HasPrefix(s, "/") {
		most := 103
		if goos == "linux" {
			most = 107
		}
		switch {
		case path.Clean(s) != s:
			return socket{}, refuse("the description's socket %q is not a path in its clean form", s)
		case len(s) > most:
			return socket{}, refuse("the description's socket %q is %d bytes, and a socket's address on %s holds a path of %d", s, len(s), goos, most)
		}
		return socket{path: s}, nil
	}
	addr, err := netip.ParseAddrPort(s)
	switch {
	case err != nil:
		return socket{}, refuse("the description's socket %q is neither an absolute path nor an IP address and a port: %v", s, err)
	case addr.Port() == 0:
		return socket{}, refuse("the description's socket %q has the port 0, so the system would choose one the program is not told", s)
	case addr.Addr().Zone() != "":
		return socket{}, refuse("the description's socket %q names the zone %q, which systemd would read as a specifier", s, addr.Addr().Zone())
	}
	return socket{addr: addr}, nil
}

// socketPath is the path of sock, and "" for no socket or an address.
func socketPath(sock *socket) string {
	if sock == nil {
		return ""
	}
	return sock.path
}

// Policy is when the system runs a service's program again after it ends.
type Policy int

const (
	// RestartNever is a program not run again when it ends.
	RestartNever Policy = iota
	// RestartOnFailure on Windows is a program tried again only when it could not be started, a
	// minute apart; the task asks for 999 times. One that ran and ended is not run again there,
	// whatever its exit code, and not when it is killed. On Linux and macOS it is a program run
	// again when it ends with an exit code other than 0 or by a signal.
	RestartOnFailure
	// RestartAlways is a program run again whenever it ends. Task Scheduler has no such setting,
	// so on Windows it is refused.
	RestartAlways
)

// Priority is how the system schedules a service's program against the others it runs.
type Priority int

const (
	// PriorityDefault is the system's own scheduling: the plan writes no key for it.
	PriorityDefault Priority = iota
	// PriorityInteractive is a program a person waits on. On macOS it is ProcessType Interactive,
	// which launchd runs without the resource limits it puts on a job that names none. On Linux it
	// is CPUWeight=200 and IOWeight=200, twice the default share, and no Nice=, since a nice below
	// zero needs a privilege a user's manager lacks. On Windows it is the task's Priority 4, a
	// normal priority class, where a task that names none runs at 7, below normal.
	PriorityInteractive
	// PriorityBackground is a program that may wait for the others. On macOS it is ProcessType
	// Background, which launchd throttles in CPU and I/O. On Linux it is Nice=10, CPUWeight=20 and
	// IOWeight=20, a fifth of the default share. On Windows it is the task's Priority 7, below
	// normal, written though it is Task Scheduler's own default.
	PriorityBackground
)

// Plan is d rendered as this system's plan: on Linux a unit Name.service in the scope's first
// folder, wanted by default.target (User) or multi-user.target (System), and with Sockets a unit
// Name.socket beside it, wanted by sockets.target; on macOS a plist in the
// scope's folder that runs at load; with OnDemand neither the unit Name.service is wanted by a target
// nor the plist runs at load; on Windows a task's XML started at logon (User) or at boot
// (System) with no time limit. What it cannot render is refused with ErrUsage, and a % in the
// program or its arguments on Windows with ErrPercent. A system with no tool is ErrAbsent.
func (d Description) Plan() (Plan, error) {
	h := here()
	if h.err != nil {
		return Plan{}, h.err
	}
	return render(h, d)
}

func render(h host, d Description) (Plan, error) {
	folders := h.folders
	switch {
	case d.Scope == System:
		folders = h.system
	case d.Scope != User:
		return Plan{}, refuse("the description's scope is %d, which is neither User nor System", d.Scope)
	case d.Account != "":
		return Plan{}, refuse("the description names the account %q for a User plan, and only the computer's manager runs a program as another account", d.Account)
	}
	if err := checkName(d.Name); err != nil {
		return Plan{}, err
	}
	if err := checkFields(h.goos, d); err != nil {
		return Plan{}, err
	}
	var sock *socket
	if len(d.Sockets) == 1 && (h.goos == "linux" || h.goos == "darwin") {
		s, err := parseSocket(h.goos, d.Sockets[0])
		if err != nil {
			return Plan{}, err
		}
		sock = &s
	}
	return planOn(h.goos, folders, d, sock)
}

// checkFields refuses a description whose program, restart, priority, title, folder, log, environment,
// count of sockets or OnDemand goos cannot take, in that order. The title's refusals are every system's.
func checkFields(goos string, d Description) error {
	switch {
	case len(d.Argv) == 0 || !absolute(goos, d.Argv[0]):
		return refuse("the description's program %q is not an absolute path", d.Argv)
	case d.Restart < RestartNever || d.Restart > RestartAlways:
		return refuse("the description's restart is %d, which is none of RestartNever, RestartOnFailure and RestartAlways", d.Restart)
	case d.Priority < PriorityDefault || d.Priority > PriorityBackground:
		return refuse("the description's priority is %d, which is none of PriorityDefault, PriorityInteractive and PriorityBackground", d.Priority)
	case d.OneShot && d.Restart == RestartAlways:
		return refuse("the description is one-shot and restarts always, so its program would never be done")
	case d.RestartDelay < 0 || d.RestartDelay%time.Second != 0:
		return refuse("the description's restart delay is %v, and launchd's ThrottleInterval is a whole number of seconds, so a delay is one second or more, in seconds", d.RestartDelay)
	case d.RestartDelay > 0 && d.Restart == RestartNever:
		return refuse("the description has a restart delay of %v and restarts never, so nothing would wait it out", d.RestartDelay)
	}
	if err := checkTitle(d.Title); err != nil {
		return err
	}
	for what, p := range map[string]string{"folder": d.Dir, "log": d.Log} {
		if p != "" && (!absolute(goos, p) || goos != "windows" && path.Clean(p) != p) {
			return refuse("the description's %s %q is not an absolute path in its clean form", what, p)
		}
	}
	for _, kv := range d.Env {
		if name, _, ok := strings.Cut(kv, "="); !ok || !envName(name) {
			return refuse("the environment entry %q is not NAME=value with NAME a letter or '_' and then letters, digits and '_'", kv)
		}
	}
	return checkSockets(d)
}

// checkSockets refuses more than one socket, and OnDemand with no socket or with a restart.
func checkSockets(d Description) error {
	switch {
	case len(d.Sockets) > 1:
		return refuse("the description has %d sockets, and takes one", len(d.Sockets))
	case d.OnDemand && len(d.Sockets) == 0:
		return refuse("the description is on demand and has no socket, so nothing would start its program")
	case d.OnDemand && d.Restart != RestartNever:
		return refuse("the description is on demand and restarts its program, and launchd starts a job that it is to keep running when it takes the plist, before any connection: on demand takes RestartNever")
	}
	return nil
}

// titleMost is how many bytes of a unit's line Description= leaves a title: go-systemd's reader, which
// Program reads a unit with, takes a line and its end of SYSTEMD_LINE_MAX bytes.
const titleMost = unit.SYSTEMD_LINE_MAX - len("Description=") - len("\n")

// checkTitle refuses a title a system would show as another text, or drop, or read as more than one
// value. systemd ends the line at a line end, joins the next to one that ends in a backslash, drops
// whitespace at either end, and a newer one ignores a description with a control character, a
// noncharacter or text that is not UTF-8; XML holds neither U+FFFE nor U+FFFF, which xmlText would replace; and Task
// Scheduler reads $(@ as a text to look up in a DLL.
func checkTitle(t string) error {
	switch {
	case !utf8.ValidString(t):
		return refuse("the description's title %q is not UTF-8", t)
	case strings.ContainsFunc(t, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Noncharacter_Code_Point, r) }):
		return refuse("the description's title %q holds a control character or a Unicode noncharacter, and it is one line of text", t)
	case strings.TrimSpace(t) != t:
		return refuse("the description's title %q starts or ends in whitespace, which systemd drops", t)
	case strings.HasSuffix(t, `\`):
		return refuse("the description's title %q ends in a backslash, which joins a unit's next line to it", t)
	case strings.Contains(t, "$(@"):
		return refuse("the description's title %q holds $(@, which Task Scheduler reads as a text in a DLL", t)
	case len(unitTitle(t)) > titleMost:
		return refuse("the description's title is %d bytes with each %% doubled, and a unit's line leaves it %d", len(unitTitle(t)), titleMost)
	}
	return nil
}

// unitTitle is the title t as a unit's Description=, which systemd takes unquoted but for %
// specifiers.
func unitTitle(t string) string { return strings.ReplaceAll(t, "%", "%%") }

// planOn is d's plan on goos, its files in the first of folders: a unit, and a socket unit when sock
// is given, on Linux; a plist on macOS; a task's XML, kept in no folder, on Windows.
func planOn(goos string, folders []string, d Description, sock *socket) (Plan, error) {
	switch goos {
	case "linux":
		name := d.Name + ".service"
		body, err := unitFile(d)
		if err != nil {
			return Plan{}, err
		}
		files := []File{{Path: filepath.Join(folders[0], name), Body: body}}
		if sock != nil {
			body, err := socketUnit(d.Name, *sock)
			if err != nil {
				return Plan{}, err
			}
			files = append(files, File{Path: filepath.Join(folders[0], d.Name+".socket"), Body: body})
		}
		return Plan{Name: name, Scope: d.Scope, Files: files, Log: d.Log, Socket: socketPath(sock)}, nil
	case "darwin":
		return Plan{Name: d.Name, Scope: d.Scope, Files: []File{{Path: filepath.Join(folders[0], d.Name+".plist"), Body: launchdPlist(d, sock)}}, Log: d.Log, Socket: socketPath(sock)}, nil
	case "windows":
		body, err := task(d)
		return Plan{Name: d.Name, Scope: d.Scope, Files: []File{{UTF16: true, Body: body}}}, err
	}
	return Plan{}, errAbsent
}

// absolute says whether p is an absolute path on goos: from the root on Linux and macOS, and on
// Windows from a drive's root (C:\) or a share (\\server\share).
func absolute(goos, p string) bool {
	if goos != "windows" {
		return strings.HasPrefix(p, "/")
	}
	return strings.HasPrefix(p, `\\`) || len(p) > 2 && p[1] == ':' && p[2] == '\\' && ('a' <= p[0]|0x20 && p[0]|0x20 <= 'z')
}

func envName(s string) bool {
	for i, r := range s {
		letter := 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || r == '_'
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return s != ""
}

// unitFile is d as a systemd service, written by go-systemd's serializer. The serializer writes
// each value as it is given, so each is quoted first: Quote writes a newline or a carriage return
// as an escape, and check refuses a NUL, so every value is one line. An Environment= line takes %
// as a specifier but no $, so a value is quoted as an argument is, with its $ left single. User=
// takes no quoting and no $$, so the account is written as it is, and one that holds whitespace,
// a control character, a quote, a backslash or a % is refused. WorkingDirectory= and the append:
// of StandardOutput= and StandardError= take a path unquoted, with % as a specifier (unitPath).
// Description= takes the title as it is but for its %, as unitTitle writes it: checkTitle has refused
// what would be more than one line. A description on demand has no [Install] section, so no target
// wants its unit.
func unitFile(d Description) (string, error) {
	service := func(name, value string) *unit.UnitOption { return unit.NewUnitOption("Service", name, value) }
	var opts []*unit.UnitOption
	if d.Title != "" {
		opts = append(opts, unit.NewUnitOption("Unit", "Description", unitTitle(d.Title)))
	}
	if d.OneShot {
		opts = append(opts, service("Type", "oneshot"))
	}
	args := make([]string, len(d.Argv))
	for i, a := range d.Argv {
		args[i] = Quote("linux", a)
	}
	opts = append(opts, service("ExecStart", strings.Join(args, " ")))
	if d.Dir != "" {
		dir, err := unitPath("folder", d.Dir)
		if err != nil {
			return "", err
		}
		opts = append(opts, service("WorkingDirectory", dir))
	}
	for _, kv := range d.Env {
		opts = append(opts, service("Environment", strings.ReplaceAll(Quote("linux", kv), "$$", "$")))
	}
	if d.Log != "" {
		log, err := unitPath("log", d.Log)
		if err != nil {
			return "", err
		}
		opts = append(opts, service("StandardOutput", "append:"+log), service("StandardError", "append:"+log))
	}
	if len(d.Sockets) > 0 {
		opts = append(opts, service("Sockets", d.Name+".socket"))
	}
	opts = append(opts, service("Restart", [...]string{"no", "on-failure", "always"}[d.Restart]))
	if d.RestartDelay > 0 {
		opts = append(opts, service("RestartSec", strconv.FormatInt(int64(d.RestartDelay/time.Second), 10)))
	}
	switch d.Priority {
	case PriorityDefault:
	case PriorityInteractive:
		opts = append(opts, service("CPUWeight", "200"), service("IOWeight", "200"))
	case PriorityBackground:
		opts = append(opts, service("Nice", "10"), service("CPUWeight", "20"), service("IOWeight", "20"))
	}
	if strings.ContainsFunc(d.Account, unquotable) {
		return "", refuse("the description's account %q holds whitespace, a control character, a quote, a backslash or a %%, and systemd's User= takes its value as written, unquoted, but for %% specifiers", d.Account)
	}
	if d.Account != "" {
		opts = append(opts, service("User", d.Account))
	}
	if !d.OnDemand {
		opts = append(opts, unit.NewUnitOption("Install", "WantedBy", map[Scope]string{User: "default.target", System: "multi-user.target"}[d.Scope]))
	}
	body, err := io.ReadAll(unit.Serialize(opts))
	return string(body), err
}

// socketUnit is the unit name.socket that listens on s for name.service, which systemd starts on a
// connection and hands the socket named name (FileDescriptorName=). A path is written as unitPath
// writes it, and its socket made 0600.
func socketUnit(name string, s socket) (string, error) {
	listen := s.addr.String()
	if s.path != "" {
		p, err := unitPath("socket", s.path)
		if err != nil {
			return "", err
		}
		listen = p
	}
	opts := []*unit.UnitOption{unit.NewUnitOption("Socket", "ListenStream", listen), unit.NewUnitOption("Socket", "FileDescriptorName", name)}
	if s.path != "" {
		opts = append(opts, unit.NewUnitOption("Socket", "SocketMode", "0600"))
	}
	opts = append(opts, unit.NewUnitOption("Install", "WantedBy", "sockets.target"))
	body, err := io.ReadAll(unit.Serialize(opts))
	return string(body), err
}

// unitPath is the path p as a systemd setting that takes a path unquoted, its % doubled, or the
// refusal of one that holds a control character or a backslash, or ends in whitespace: systemd ends
// a line at a newline, joins the next to one that ends in a backslash, and drops the whitespace at
// a value's end.
func unitPath(what, p string) (string, error) {
	if strings.ContainsFunc(p, unicode.IsControl) || strings.Contains(p, `\`) || strings.TrimRightFunc(p, unicode.IsSpace) != p {
		return "", refuse("the description's %s %q holds a control character or a backslash, or ends in whitespace, and systemd takes a path unquoted", what, p)
	}
	return strings.ReplaceAll(p, "%", "%%"), nil
}

// unquotable says whether r is one a systemd value that takes no quoting cannot hold as written:
// whitespace, a control character, a quote, a backslash or a %.
func unquotable(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune(`"'\%`, r)
}

// launchdPlist is d as a launchd job that runs at load, unless d is on demand, with sock, when there is one, as its
// Sockets entry keyed d.Name: a path's socket made 0600 (SockPathMode, which a plist gives in
// decimal), and an address as its node and service.
func launchdPlist(d Description, sock *socket) string {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<plist version=\"1.0\"><dict>\n")
	b.WriteString("<key>Label</key><string>" + Quote("darwin", d.Name) + "</string>\n<key>ProgramArguments</key><array>")
	for _, a := range d.Argv {
		b.WriteString("<string>" + Quote("darwin", a) + "</string>")
	}
	b.WriteString("</array>\n")
	if d.Dir != "" {
		b.WriteString("<key>WorkingDirectory</key><string>" + Quote("darwin", d.Dir) + "</string>\n")
	}
	if !d.OnDemand {
		b.WriteString("<key>RunAtLoad</key><true/>\n")
	}
	if len(d.Env) > 0 {
		b.WriteString("<key>EnvironmentVariables</key><dict>")
		for _, kv := range d.Env {
			name, value, _ := strings.Cut(kv, "=")
			b.WriteString("<key>" + name + "</key><string>" + Quote("darwin", value) + "</string>")
		}
		b.WriteString("</dict>\n")
	}
	if d.Log != "" {
		log := Quote("darwin", d.Log)
		b.WriteString("<key>StandardOutPath</key><string>" + log + "</string>\n<key>StandardErrorPath</key><string>" + log + "</string>\n")
	}
	b.WriteString([...]string{"", "<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>\n", "<key>KeepAlive</key><true/>\n"}[d.Restart])
	if d.RestartDelay > 0 {
		b.WriteString("<key>ThrottleInterval</key><integer>" + strconv.FormatInt(int64(d.RestartDelay/time.Second), 10) + "</integer>\n")
	}
	b.WriteString([...]string{"", "<key>ProcessType</key><string>Interactive</string>\n", "<key>ProcessType</key><string>Background</string>\n"}[d.Priority])
	if d.Account != "" {
		b.WriteString("<key>UserName</key><string>" + Quote("darwin", d.Account) + "</string>\n")
	}
	if sock != nil {
		b.WriteString("<key>Sockets</key><dict><key>" + Quote("darwin", d.Name) + "</key><dict><key>SockType</key><string>stream</string>")
		if sock.path != "" {
			b.WriteString("<key>SockPathName</key><string>" + Quote("darwin", sock.path) + "</string><key>SockPathMode</key><integer>384</integer>")
		} else {
			b.WriteString("<key>SockNodeName</key><string>" + sock.addr.Addr().String() + "</string><key>SockServiceName</key><string>" + strconv.Itoa(int(sock.addr.Port())) + "</string>")
		}
		b.WriteString("</dict></dict>\n")
	}
	b.WriteString("</dict></plist>\n")
	return b.String()
}

// systemTaskSD is the DACL a System task is registered with: protected, so it inherits none of
// the Task Scheduler's root folder's, which grants the built-in Administrator account (LA) by its
// own SID, and granting the Administrators group and SYSTEM alone, so no user's token that is not
// elevated may run, end, change or delete the computer's task.
const systemTaskSD = "D:P(A;;FA;;;BA)(A;;FA;;;SY)"

// task is d as a Task Scheduler task, or its refusal. A System task carries systemTaskSD.
func task(d Description) (string, error) {
	switch {
	case len(d.Env) > 0:
		return "", refuse("the description sets %d environment entries, and Task Scheduler gives a task no environment of its own", len(d.Env))
	case d.Restart == RestartAlways:
		return "", refuse("the description restarts always, and Task Scheduler runs again only a task whose program could not be started")
	case d.Log != "":
		return "", refuse("the description's log is %q, and Task Scheduler keeps no output of a task", d.Log)
	case d.RestartDelay != 0:
		return "", refuse("the description's restart delay is %v, and the package's task is tried again a minute apart", d.RestartDelay)
	case len(d.Sockets) > 0:
		return "", refuse("the description's socket is %q, and Task Scheduler holds no socket to hand a task", d.Sockets[0])
	case strings.Contains(strings.Join(d.Argv, "")+d.Dir, "%"):
		return "", errPercent
	}
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-16\"?>\n<Task version=\"1.2\" xmlns=\"http://schemas.microsoft.com/windows/2004/02/mit/task\">\n")
	info := ""
	if d.Scope == System {
		info = "<SecurityDescriptor>" + systemTaskSD + "</SecurityDescriptor>"
	}
	if d.Title != "" {
		info += "<Description>" + xmlText(d.Title) + "</Description>"
	}
	if info != "" {
		b.WriteString("<RegistrationInfo>" + info + "</RegistrationInfo>\n")
	}
	b.WriteString(map[Scope]string{User: "<Triggers><LogonTrigger><Enabled>true</Enabled></LogonTrigger></Triggers>\n", System: "<Triggers><BootTrigger><Enabled>true</Enabled></BootTrigger></Triggers>\n"}[d.Scope])
	context := "" // a User task runs as the account that installs it, its default principal
	if d.Scope == System {
		account, logon := cmp.Or(d.Account, "S-1-5-18"), "S4U"
		if account == "S-1-5-18" || account == "S-1-5-19" || account == "S-1-5-20" {
			logon = "ServiceAccount"
		}
		b.WriteString("<Principals><Principal id=\"Author\"><UserId>" + xmlText(account) + "</UserId><LogonType>" + logon + "</LogonType></Principal></Principals>\n")
		context = ` Context="Author"`
	}
	b.WriteString("<Settings><Enabled>true</Enabled><ExecutionTimeLimit>PT0S</ExecutionTimeLimit><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>")
	if d.Restart == RestartOnFailure {
		b.WriteString("<RestartOnFailure><Interval>PT1M</Interval><Count>999</Count></RestartOnFailure>")
	}
	b.WriteString([...]string{"", "<Priority>4</Priority>", "<Priority>7</Priority>"}[d.Priority])
	args := make([]string, len(d.Argv)-1)
	for i, a := range d.Argv[1:] {
		args[i] = Quote("windows", a)
	}
	b.WriteString("</Settings>\n<Actions" + context + "><Exec><Command>" + xmlText(d.Argv[0]) + "</Command>")
	if len(args) > 0 {
		b.WriteString("<Arguments>" + strings.Join(args, " ") + "</Arguments>")
	}
	if d.Dir != "" {
		b.WriteString("<WorkingDirectory>" + xmlText(d.Dir) + "</WorkingDirectory>")
	}
	b.WriteString("</Exec></Actions>\n</Task>\n")
	return b.String(), nil
}
