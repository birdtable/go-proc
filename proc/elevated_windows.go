package proc

import "golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: whether the process's token is elevated is x/sys's call alone

// Elevated says whether Windows reads this process's token as elevated. Windows reads a token by
// its privileges and groups, whatever UAC did, so the token of a member of Backup Operators, or a
// service account's own (LOCAL SERVICE, NETWORK SERVICE, a virtual or managed account), is elevated
// without Administrators, and the token UAC split for a member of Administrators is not elevated. It
// is not whether the account is in Administrators. On Linux, macOS and the other Unix systems it is
// whether the effective user id is 0 (root).
func Elevated() bool { return !windows.GetCurrentProcessToken().IsElevated() }
