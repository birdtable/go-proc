package service

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/birdtable/go-proc/internal/systemd"
	"github.com/birdtable/go-proc/proc"
)

// host is the system the calls act on: its name as runtime.GOOS gives it, the account launchctl
// addresses its login session by, and the folders a plan's files may be in, or why they could not
// be found. readlink is nil but in a test of the package, which plants the enable links systemctl
// makes without the privilege Windows wants for a symbolic link; linkReader takes it only under
// testing.Testing(). staged is nil but in a test of the package too, which makes a file in a
// Windows task's folder before the task's XML is written there, as another account could; staging
// runs it only under testing.Testing(). task is what such a test plants for a Windows task's folder
// as it is read back and removed (taskSeams). waits is zero but in a test of the package, which sets
// how long the wait after a bootout is (bootoutWaits). system is the folders of a System plan, admin says
// whether the caller runs as root or elevated with Administrators, and elevated whether its token
// is elevated at all (proc.Elevated). The four before mountKind are what Check asks: booted whether systemd is
// the init, runtime this process's XDG_RUNTIME_DIR, private the paths the socket of the user's systemd
// manager may be at, the account's own last, and scheduler whether Windows's Task Scheduler service
// runs. mountKind is nil but in a test of the package, which says by it what kind of file system a path
// is on; notTranslocated takes it only under testing.Testing(). table is nil but in such a test too,
// which has the process table be one that cannot be read (procTable).
type host struct {
	goos      string
	uid       int
	folders   []string
	err       error
	system    []string
	admin     bool
	elevated  bool
	readlink  func(string) (string, error)
	staged    func(dir string)
	task      taskSeams
	waits     waits
	booted    func() (bool, error)
	runtime   string
	private   []string
	scheduler func() (bool, error)
	mountKind func(path string) (string, error)
	table     func() (map[int]proc.Proc, error)
}

// linkReader reads a symbolic link: os.Readlink, or under testing.Testing() the reader a test of
// the package planted in the host.
func (h host) linkReader() func(string) (string, error) {
	if testing.Testing() && h.readlink != nil {
		return h.readlink
	}
	return os.Readlink
}

// staging runs, under testing.Testing() alone, what a test of the package planted in the host for a
// Windows task's folder dir, once it is made and before the task's XML is written in it.
func (h host) staging(dir string) {
	if testing.Testing() && h.staged != nil {
		h.staged(dir)
	}
}

// procTable is proc.Table, or under testing.Testing() the table a test of the package planted in the host.
func (h host) procTable() func() (map[int]proc.Proc, error) {
	if testing.Testing() && h.table != nil {
		return h.table
	}
	return proc.Table
}

// here is this system as a host.
func here() host {
	h := host{goos: runtime.GOOS, uid: os.Getuid(), system: systemFoldersOf(runtime.GOOS), admin: admin(), elevated: elevated()}
	h.folders, h.err = foldersOf(h.goos, h.uid)
	h.booted, h.scheduler = systemd.IsInit, schedulerRuns
	h.runtime = os.Getenv("XDG_RUNTIME_DIR") //nolint:forbidigo // cli.config.3: systemctl --user reads this one name to find the user's manager, and Check looks where it looked
	h.private = privateSockets(h.runtime, h.uid)
	return h
}

// privateSockets are the paths the socket of uid's systemd manager may be at, which systemctl --user
// connects to: beneath xdg, the XDG_RUNTIME_DIR it reads, when that is set, and beneath the folder
// logind gives the account.
func privateSockets(xdg string, uid int) []string {
	own := filepath.Join("/run/user", strconv.Itoa(uid))
	folders := []string{own}
	if xdg != "" && filepath.Clean(xdg) != own {
		folders = []string{xdg, own}
	}
	for i, f := range folders {
		folders[i] = filepath.Join(f, "systemd", "private")
	}
	return folders
}

// elevated says whether the caller's token is elevated, or on Unix whether it runs as root.
func elevated() bool { return proc.Elevated() }

// scope is the folders a plan of scope s may be in on h, or its refusal: a scope that is neither
// User nor System, or a System plan that a caller who is not an administrator asks to change
// (changes), or on Windows to read at all.
func (h host) scope(s Scope, changes bool) ([]string, error) {
	switch {
	case s == User:
		return h.folders, nil
	case s != System:
		return nil, refuse("the plan's scope is %d, which is neither User nor System", s)
	case h.admin || !changes && h.goos != "windows":
		return h.system, nil
	case h.goos == "windows" && h.elevated:
		return nil, refuse(elevatedWithoutAdmins)
	case h.goos == "windows":
		return nil, refuse("the plan is the computer's (System), and the caller's token is not elevated: a System task is installed, removed, run, ended and read by an elevated caller alone")
	}
	return nil, refuse("the plan is the computer's (System), and the caller does not run as root: a System unit is installed, removed, started and restarted by root alone")
}

// elevatedWithoutAdmins is the refusal of a Windows caller whose token Windows reads as elevated, by
// its privileges and groups whatever UAC did, and that holds no Administrators: of every call of a
// System plan, as for any caller that is not an administrator, and of a User install (createTask).
const elevatedWithoutAdmins = "the caller's token is elevated without the Administrators group: Windows reads a token as elevated by its privileges and groups, whatever UAC did, so a member of Backup Operators or another privileged group and a service account's own token (LOCAL SERVICE, NETWORK SERVICE, a virtual or managed account) are elevated without it. Such a token is refused every call of a System plan, which is the Administrators' alone, and the install of a User plan, whose task.xml would be written where a token with fewer rights may rewrite it before the elevated schtasks reads it. Use a token that holds Administrators, the one way for a service account; a user whose token UAC split may install a User task from the token it did not elevate"

// SystemFolders are the folders a System plan's files may be in on this system, and every call
// refuses a file of one in any other: on Linux /etc/systemd/system, where systemctl enable makes its
// links, and /run/systemd/system, which systemd's system manager reads and which is emptied at boot;
// on macOS /Library/LaunchDaemons. Each is a folder the tool itself reads from. On Windows there are
// none, as for Folders. It is ErrAbsent on a system with no tool.
func SystemFolders() ([]string, error) {
	if folders := systemFoldersOf(runtime.GOOS); folders != nil {
		return folders, nil
	}
	return nil, errAbsent
}

func systemFoldersOf(goos string) []string {
	switch goos {
	case "linux":
		return []string{"/etc/systemd/system", "/run/systemd/system"}
	case "darwin":
		return []string{"/Library/LaunchDaemons"}
	case "windows":
		return []string{}
	}
	return nil
}

// Folders are the folders a plan's files may be in on this system, and every call refuses a file in
// any other: on Linux the user's systemd folder in the configuration home, where systemctl enable
// makes its links, and /run/user/<uid>/systemd/user, which systemd's user manager reads and which is
// emptied at logout; on macOS ~/Library/LaunchAgents. Each is a folder the tool itself reads from,
// and the package names none of its own. On Windows there are none: schtasks reads a task's XML
// once, so the package keeps no file of the task, and a Windows plan's file has an empty Path. It is
// ErrAbsent on a system with no tool.
func Folders() ([]string, error) {
	h := here()
	return h.folders, h.err
}

func foldersOf(goos string, uid int) ([]string, error) {
	switch goos {
	case "linux":
		config, err := os.UserConfigDir()
		if err != nil {
			return nil, fmt.Errorf("the user's systemd folder could not be found: %w", err)
		}
		return []string{filepath.Join(config, "systemd", "user"), filepath.Join("/run/user", strconv.Itoa(uid), "systemd", "user")}, nil
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("the user's LaunchAgents folder could not be found: %w", err)
		}
		return []string{filepath.Join(home, "Library", "LaunchAgents")}, nil
	case "windows":
		return []string{}, nil
	}
	return nil, errAbsent
}
