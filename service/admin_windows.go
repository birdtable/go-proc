package service

import (
	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: whether the process's token holds Administrators is x/sys's call alone

	"github.com/birdtable/go-proc/proc"
)

// admin says whether the caller may change the computer's tasks: its token is elevated
// (proc.Elevated) and holds the Administrators group enabled, not deny-only as UAC's token that is
// not elevated holds it.
func admin() bool {
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return false
	}
	on, err := windows.Token(0).IsMember(admins)
	return err == nil && on && proc.Elevated()
}
