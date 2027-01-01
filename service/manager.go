package service

import "strconv"

// A Manager is the system's own manager of services that Install, Remove, Enable, Disable, Query,
// Start, Stop, Restart, Move and Detail drive, for a User plan and a System plan alike. HostManager
// says which one it is on this host.
type Manager int

const (
	// ManagerNone is a system with no manager the package drives, where every call is ErrAbsent.
	ManagerNone Manager = iota
	// ManagerLaunchd is launchd on macOS, driven by launchctl: a plan is a plist, its Name the
	// plist's Label.
	ManagerLaunchd
	// ManagerSystemd is systemd on Linux, the user's manager for a User plan and the system manager
	// for a System plan, driven by systemctl: a plan is a unit, its Name with its suffix.
	ManagerSystemd
	// ManagerTaskScheduler is Task Scheduler on Windows, driven by schtasks: a plan is a task's XML,
	// kept in no file.
	ManagerTaskScheduler
)

// String is the manager's own name: none, launchd, systemd or Task Scheduler, and Manager(n) for a
// value that is none of the four.
func (m Manager) String() string {
	switch m {
	case ManagerNone:
		return "none"
	case ManagerLaunchd:
		return "launchd"
	case ManagerSystemd:
		return "systemd"
	case ManagerTaskScheduler:
		return "Task Scheduler"
	}
	return "Manager(" + strconv.Itoa(int(m)) + ")"
}

// launchctl, systemctl and schtasks are the managers' tools: Tool answers with them, and each argv
// the package gives a Runner starts with one.
const launchctl, systemctl, schtasks = "launchctl", "systemctl", "schtasks"

// Tool is the name of the program every call drives the manager by: launchctl, systemctl or
// schtasks, and "" for ManagerNone. It is the first word of each argv a Runner is given, so a test's
// fake can stand in for it.
func (m Manager) Tool() string {
	switch m {
	case ManagerNone:
		return ""
	case ManagerLaunchd:
		return launchctl
	case ManagerSystemd:
		return systemctl
	case ManagerTaskScheduler:
		return schtasks
	}
	return ""
}

// KeepsDisabled says whether a unit that Disable turned off stays installed, so that the system
// itself keeps the "off" and Query reads it. It is true for systemd and Task Scheduler. It is false
// for launchd, whose plist Disable removes, so a caller that shows the "off" keeps it itself, and for
// ManagerNone.
func (m Manager) KeepsDisabled() bool {
	return m == ManagerSystemd || m == ManagerTaskScheduler
}

// BootCommand is the command a person runs so that their User units start at boot with nobody logged
// in, or nil where there is none. No manager starts a unit that Description.Plan renders for User
// then by itself. For systemd it is loginctl enable-linger, to which the caller adds the account's
// name; for the others it is nil, and what starts at boot there is a System plan. The package never
// runs it, and does not say whether lingering is on already. Each call gives a slice of its own.
func (m Manager) BootCommand() []string {
	if m == ManagerSystemd {
		return []string{"loginctl", "enable-linger"}
	}
	return nil
}

// DefaultPATH is the PATH the manager gives a unit whose description sets none, and whether the package
// knows it. ok is false, with an empty path, where there is no one answer, and a caller then sets a PATH
// of its own or asks the system.
//
// For launchd it is /usr/bin:/bin:/usr/sbin:/sbin, the _PATH_STDPATH of Apple's paths.h. Apple does not
// document it as a job's PATH: it is what a user's agent was seen to get, and no daemon was looked at.
// launchctl config changes it on a Mac, which this does not read.
//
// systemd's differs by distribution, and between the system manager and a user's. Task Scheduler gives
// a task no environment of its own.
func (m Manager) DefaultPATH() (path string, ok bool) {
	if m == ManagerLaunchd {
		return "/usr/bin:/bin:/usr/sbin:/sbin", true
	}
	return "", false
}

// HostManager names the service manager that Install, Enable, Disable, Start, Stop, Restart, Move and
// Remove drive on this host. Query and Detail ask the same one. It is ManagerSystemd on Linux,
// ManagerLaunchd on macOS, ManagerTaskScheduler on Windows, and ManagerNone on any other system,
// where every call is ErrAbsent, so a caller branches on it without asking which system it runs on.
func HostManager() Manager {
	return managerOf(here().goos)
}

// managerOf is the manager the calls drive on goos; ManagerNone is the one toolOf refuses as
// ErrAbsent.
func managerOf(goos string) Manager {
	switch goos {
	case "linux":
		return ManagerSystemd
	case "darwin":
		return ManagerLaunchd
	case "windows":
		return ManagerTaskScheduler
	}
	return ManagerNone
}
