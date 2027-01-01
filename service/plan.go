// Package service installs, removes, queries, starts, restarts and moves one service or timer, the user's
// or the computer's (Scope), built on the system's own tool: systemctl on Linux, launchctl on macOS,
// schtasks on Windows. It adds a refusal, before anything is written, of what a tool would misread,
// and reads only machine answers, but on macOS, where launchd gives none for a pid or for its list of
// disabled labels: Detail, Restart and Move read the keys launchctl print prints, and Install, Enable,
// Query, Move and Detail the list launchctl print-disabled prints. The app gives each unit, plist and
// task body as text, and the Runner. It uses the standard library,
// github.com/coreos/go-systemd/v22/unit on every system for the systemd unit a Description writes,
// and golang.org/x/sys on Windows. Check says whether the system's manager runs here, before a plan is
// made. What each call runs, refuses and does not hold is in
// https://github.com/birdtable/go-proc/blob/main/docs/service.md.
package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"
)

// A Plan is one unit as the system's tool names it, and the files that make it.
type Plan struct {
	// Name is the unit as the tool addresses it: a systemd unit with its suffix (app.timer), a
	// launchd label (com.example.app), which is the Label of its plist, or a Task Scheduler task in
	// its root folder (app). It is lower-case ASCII letters, digits, '.', '-' and '_', at most 230
	// bytes, starts with neither '-' nor '.' and does not end in '.', and its part before its first
	// '.' is no Windows device name (con, prn, aux, nul, com0 to com9, lpt0 to lpt9), on every
	// system, as names that differ by case alone are one task on Windows and one plist on macOS.
	Name string
	// Scope is whose unit it is: the user's (User, the zero value) or the computer's (System).
	Scope Scope
	// Files are written, in order, before the tool is run, each in one of the scope's folders
	// (Folders for User, SystemFolders for System). On Linux a file whose name ends .socket, other
	// than Name, is a socket unit, its name one the package takes: Install enables it with Name,
	// Remove drops it before Name, and Query answers Installed and Enabled only when it is both. A
	// <stem>.service whose body has no [Install] section, beside its <stem>.socket that has one, is a
	// service that only its socket starts (Description.OnDemand), and Install enables the socket unit
	// alone; on macOS it is a plist with Sockets and no RunAtLoad, KeepAlive or other key that starts
	// it. On macOS there is one, the plist that launchctl bootstraps. On Windows there is one, the task's
	// XML, with an empty Path: Install writes it to a folder of its own in the system's temp
	// folder, has schtasks read it there and removes the folder, so the package keeps no file of a
	// task.
	Files []File
	// Log is the file the unit's body appends the program's output to (Description.Log), an
	// absolute path in its clean form, or empty. Install makes it owner-only (0600) when it is
	// absent, before the tool takes the unit, and refuses one already there that is not a regular
	// file, a symbolic link among them, or that grants its group or others any permission, before
	// anything else is written. Remove leaves it, so it can be read while the unit is gone. On
	// Windows a Plan with Log is refused.
	Log string
	// Socket is the path of the Unix socket the plan's files have the system listen on
	// (Description.Sockets), an absolute path in its clean form, or empty, as for an address. Install
	// refuses an entry already at the path that is not a socket, a symbolic link among them, before
	// anything is written: the system removes what is there to bind its socket. On Windows a Plan with
	// Socket is refused.
	Socket string
}

// Scope is whose unit a plan is, and so which of the system's managers takes it.
type Scope int

const (
	// User is the logged-in user's unit: systemctl --user on Linux, launchd's gui/<uid> session on
	// macOS, and a task of the user's on Windows.
	User Scope = iota
	// System is the computer's unit: systemd's system manager on Linux, launchd's system domain on
	// macOS with its plist in /Library/LaunchDaemons, and a task of the computer's on Windows. It
	// runs as the identity its body names (User= in the unit, UserName in the plist, the task's
	// Principal), and as root or SYSTEM where the body names none. Every call that changes it is
	// refused, before anything is written or run, unless the caller runs as root (Linux and macOS)
	// or elevated (Windows). So are Query and Detail on Windows, where the package reads that a task
	// is not held from schtasks' exit code alone, and so would not tell it from a refusal to read
	// the computer's task.
	System
)

// A File is one file a plan writes: its absolute path and its text. On Windows the path is empty.
type File struct {
	Path string
	Body string
	// UTF16 writes the body as UTF-16 little-endian with a byte order mark, as Task Scheduler
	// reads a task's XML.
	UTF16 bool
}

// Bytes is the file as it is written: the body, or with UTF16 the body in UTF-16 little-endian
// after the byte order mark FF FE.
func (f File) Bytes() []byte {
	if !f.UTF16 {
		return []byte(f.Body)
	}
	units := utf16.Encode([]rune(f.Body))
	out := make([]byte, 0, 2+2*len(units))
	out = append(out, 0xFF, 0xFE)
	for _, u := range units {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

// State is what the system's tool answers about a unit.
type State struct {
	// Installed: the system holds the unit (systemd's LoadState is loaded or masked, launchctl
	// print finds the label, schtasks finds the task), or on macOS the plan's plist is on disk as
	// the plan writes it, after Stop booted the label out or Enable wrote it.
	Installed bool
	// Enabled: it will run when its time comes, as Enable and Disable set it (systemd's
	// UnitFileState is enabled, or static for a service that only its socket starts, whose socket unit
	// is enabled; the task's Settings say Enabled and, when it has triggers, one of
	// them is on; on macOS a plist is on disk at the plan's path, as launchd takes it again at the
	// next login or boot, so a label it holds whose plist is gone is not enabled, and the label is not
	// disabled on launchd's own list, by which launchd takes no plist of it).
	Enabled bool
	// Active: systemd's ActiveState is active. It means something only with ActiveKnown.
	Active bool
	// ActiveKnown: the tool answered whether the unit runs now, as systemd does. launchctl and
	// schtasks give no machine answer for it, so on macOS and Windows it is false, and so is Active.
	ActiveKnown bool
}

// A Runner runs argv and returns what it printed, its exit code, and an error only when it could
// not be run or did not end by itself.
type Runner func(ctx context.Context, argv []string) ([]byte, int, error)

// ErrAbsent is every call on a system this package has no tool for.
var ErrAbsent = fmt.Errorf("this system has no service tool that this package drives: %w", errors.ErrUnsupported)

// ErrPercent is an install on Windows whose task holds a % in its command, its arguments or its
// working folder: Task Scheduler reads %name% there as a variable and gives the program its value,
// and gives no way to keep a % as it is.
var ErrPercent = errors.New("a % in the task's command, arguments or working folder, which Task Scheduler would read as the start of a variable")

// ErrUsage is matched by every refusal of a plan the tool would misread or that reaches past the
// package's folders, made before any file is written or any tool run, and by Enable's of a changed
// plan that only Install can take, for which the tool is first asked what runs. Check, which takes no
// plan, gives it for a scope that is neither User nor System and for a nil Runner. The error's text is
// the refusal's own.
var ErrUsage = errors.New("the plan is refused before anything is written or run")

// ErrNoLogin is Enable, or on Windows Disable, of a plan that names nothing to start it at login or
// boot, so the call has nothing to set: on Linux a unit or a socket unit of the plan whose [Install]
// names no target and no alias, other than a service that only its socket starts, and on Windows a task with no trigger, or with one that is not a
// LogonTrigger or a BootTrigger. A unit with an alias alone is taken, and starts only if another unit
// names that alias. The refusal is before anything is written or run, and matches ErrUsage too.
var ErrNoLogin = errors.New("the plan names nothing that starts it at login or boot")

// ErrOnDisabledList is Install or Enable on macOS of a plan whose label is disabled on launchd's own
// list, as launchctl disable leaves it: by launchd's manual the label cannot be loaded, at a login or
// boot either, until it is enabled there again. The error names the command that enables it, and the
// package never runs it, as someone chose to disable the label. It is given before anything is
// written or booted out, for a plist that is unchanged too, so a program that runs goes on. The plan
// is not at fault, so it does not match ErrUsage.
var ErrOnDisabledList = errors.New("launchd's list of disabled labels has the plan's label as disabled")

// errAbsent, errPercent, errUsage, errNoLogin and errOnDisabledList are what each call returns and
// matches for ErrAbsent, ErrPercent, ErrUsage, ErrNoLogin and ErrOnDisabledList: the values those were
// given here, so a value a caller or a dependency stores in one later, nil included, changes what a
// match finds and never what is refused.
var errAbsent, errPercent, errUsage, errNoLogin, errOnDisabledList = ErrAbsent, ErrPercent, ErrUsage, ErrNoLogin, ErrOnDisabledList

// usage is a refusal of a plan, which matches ErrUsage.
type usage struct{ msg string }

func (u usage) Error() string        { return u.msg }
func (u usage) Is(target error) bool { return target == errUsage }

func refuse(format string, args ...any) error { return usage{fmt.Sprintf(format, args...)} }

// noLogin is a refusal of a plan that names nothing to start it at login, which matches ErrNoLogin
// and ErrUsage.
type noLogin struct{ usage }

func (n noLogin) Is(target error) bool { return target == errNoLogin || n.usage.Is(target) }

func refuseLogin(format string, args ...any) error {
	return noLogin{usage{fmt.Sprintf(format, args...)}}
}

// onList is a refusal of a label disabled on launchd's list, which matches ErrOnDisabledList alone.
type onList struct{ msg string }

func (o onList) Error() string        { return o.msg }
func (o onList) Is(target error) bool { return target == errOnDisabledList }

// nameMax is the longest name taken, a fact of the tools: the longest Task Scheduler creates, as
// measured on Windows 10, inside its documented 238 and the file systems' 255.
const nameMax = 230

// checkName refuses a name that is not lower-case ASCII letters, digits, '.', '-' and '_', that
// starts with '-' or '.', that is longer than nameMax, that ends in '.', or whose part before its
// first '.' is a Windows device name: a tool reads *, ? and [ as a pattern of many units, - as an
// option, / as a step of launchd's domain, \ as a folder of Task Scheduler, and Task Scheduler and
// APFS read App as app, so a name is lower case, the practice of RFC 1123's DNS labels.
// Task Scheduler keeps a task as a file of its name, and the practice followed is
// Win32's file naming rules, which drop a last '.' from a file name and read a device name, with or
// without an extension, as the device. A native run on Windows 10.0.26200 found schtasks keeps app.
// and app as two tasks, so the last '.' is refused by that rule, not for a collision
// seen. A name is the same on every system, so each system refuses them.
func checkName(name string) error {
	switch {
	case name == "":
		return refuse("the unit has no name")
	case len(name) > nameMax:
		return refuse("the unit name %q is %d bytes, and a name is %d or fewer", name, len(name), nameMax)
	case name[0] == '-' || name[0] == '.':
		return refuse("the unit name %q starts with %q, which the tool would read as an option or a hidden file", name, name[0])
	}
	for _, r := range name {
		if !nameRune(r) {
			return refuse("the unit name %q holds %q; a name is lower-case ASCII letters, digits, '.', '-' and '_', so no tool reads it as a pattern, an option, a path or, by case, another name", name, r)
		}
	}
	switch stem, _, _ := strings.Cut(name, "."); {
	case name[len(name)-1] == '.':
		return refuse("the unit name %q ends in '.', which Win32's file naming rules drop from a file name, and Task Scheduler keeps a task as a file of its name", name)
	case isDevice(stem):
		return refuse("the unit name %q is the Windows device %s, with or without an extension, which Win32's file naming rules read as the device and not as a file, and Task Scheduler keeps a task as a file of its name", name, strings.ToUpper(stem))
	}
	return nil
}

// isDevice reports whether stem is one of the names Win32's file naming rules reserve for a
// device, in any case: CON, PRN, AUX, NUL, and COM and LPT each with a digit, 0 to 9.
func isDevice(stem string) bool {
	switch strings.ToUpper(stem) {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(stem) != 4 || stem[3] < '0' || stem[3] > '9' {
		return false
	}
	head := strings.ToUpper(stem[:3])
	return head == "COM" || head == "LPT"
}

func nameRune(r rune) bool {
	return 'a' <= r && r <= 'z' || '0' <= r && r <= '9' || r == '.' || r == '-' || r == '_'
}

// check refuses a plan the tool would misread, or whose files are outside folders, its scope's on
// h, before anything is written or run.
func (p Plan) check(h host, run Runner, folders []string) error {
	if run == nil {
		return refuse("the runner is nil, so no tool can be run")
	}
	switch {
	case p.Log == "":
	case h.goos == "windows":
		return refuse("the plan's log is %q, and Task Scheduler keeps no output of a task", p.Log)
	case !path.IsAbs(p.Log) || path.Clean(p.Log) != p.Log:
		return refuse("the plan's log %q is not an absolute path in its clean form", p.Log)
	}
	switch {
	case p.Socket == "":
	case h.goos == "windows":
		return refuse("the plan's socket is %q, and Task Scheduler holds no socket to hand a task", p.Socket)
	case !path.IsAbs(p.Socket) || path.Clean(p.Socket) != p.Socket:
		return refuse("the plan's socket %q is not an absolute path in its clean form", p.Socket)
	}
	return p.checkFiles(h, folders)
}

// checkFiles refuses a plan whose name or files the tool would misread, or whose files are outside
// folders.
func (p Plan) checkFiles(h host, folders []string) error {
	if err := checkName(p.Name); err != nil {
		return err
	}
	if h.goos != "linux" && len(p.Files) != 1 {
		return refuse("the plan has %d files, and on %s it is the one file the tool reads", len(p.Files), h.goos)
	}
	for _, f := range p.Files {
		switch {
		case h.goos == "windows" && f.Path != "":
			return refuse("the task's file is %q, and on Windows its Path is empty: the package keeps no file of a task, and gives schtasks the XML from a folder it makes and removes", f.Path)
		case h.goos == "windows":
			continue
		case !filepath.IsAbs(f.Path):
			return refuse("the file %q is not an absolute path", f.Path)
		case filepath.Clean(f.Path) != f.Path:
			return refuse("the file %q is not in its clean form", f.Path)
		case !slices.Contains(folders, filepath.Dir(f.Path)):
			return refuse("the file %s is not in a folder the package writes units to, which on %s are %q", f.Path, h.goos, folders)
		}
		if h.goos == "linux" {
			if err := checkUnitFile(f); err != nil {
				return err
			}
		}
	}
	if h.goos == "darwin" {
		return p.checkPlist()
	}
	return nil
}

// checkPlist refuses a plan whose plist the package could not read back, or is of another label.
func (p Plan) checkPlist() error {
	if p.Files[0].UTF16 {
		return refuse("the plist of %s is marked UTF16: the package reads a plist on disk as UTF-8, so it could neither install it again nor remove it", p.Name)
	}
	if p.Files[0].Body == "" {
		return nil // Stored's plan of a label with no plist, which Install and Enable refuse (hasBody)
	}
	label, err := plistLabel(p.Files[0].Body)
	if err != nil {
		return refuse("the plist of %s: %v", p.Name, err)
	}
	if label != p.Name {
		return refuse("the plist's Label is %q and the plan's name %q: launchctl bootstraps the Label, and the package asks for and boots out the name", label, p.Name)
	}
	return nil
}

// checkUnitFile refuses a unit file systemd would misread: a line of the caller's read as two, or a
// socket unit under a name the package does not take.
func checkUnitFile(f File) error {
	if err := oneLineEach(f); err != nil {
		return err
	}
	if base := filepath.Base(f.Path); strings.HasSuffix(base, ".socket") {
		return checkName(base)
	}
	return nil
}

// oneLineEach refuses a unit file whose bytes, as written, hold a NUL or a carriage return that does
// not end a line with the newline after it: systemd ends a line at each, so a line of the caller's
// would be read as two, and the second as a setting of its own.
func oneLineEach(f File) error {
	if cut := cutLine(f.Bytes()); cut != "" {
		return refuse("the unit file %s holds %s", f.Path, cut)
	}
	return nil
}

// cutLine is the first such byte of a unit file's b and where it is, in words, or "" with none.
func cutLine(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return fmt.Sprintf("a NUL at byte %d, where systemd ends the line", i)
	}
	for i, c := range b {
		if c == '\r' && (i+1 == len(b) || b[i+1] != '\n') {
			return fmt.Sprintf("a carriage return at byte %d with no newline after it, where systemd ends the line", i)
		}
	}
	return ""
}
