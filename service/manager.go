package service

import "strconv"

// A Manager is the system's own manager of services that Install, Remove, Query, Start, Stop,
// Restart and Detail drive, for a User plan and a System plan alike. Current says which one it is
// on this system.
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

// Current is the manager this system's calls drive, so a caller can branch on it without asking
// which system it runs on: ManagerSystemd on Linux, ManagerLaunchd on macOS, ManagerTaskScheduler
// on Windows, and ManagerNone on any other system, where every call is ErrAbsent.
func Current() Manager {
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
