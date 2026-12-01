package service

import "golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: whether the process's token is elevated and holds Administrators is x/sys's call alone

// admin says whether the caller may change the computer's tasks: its token is elevated and holds
// the Administrators group enabled, not deny-only as UAC's token that is not elevated holds it.
func admin() bool {
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return false
	}
	on, err := windows.Token(0).IsMember(admins)
	return err == nil && on && elevated()
}

// elevated says whether Windows reads the caller's token as elevated, Administrators enabled in it or
// not: it reads one by its privileges and groups, a Backup Operator's or a service account's too.
func elevated() bool { return windows.GetCurrentProcessToken().IsElevated() }
