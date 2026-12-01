package service

import "golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: whether the process's token is elevated is x/sys's call alone

// admin says whether the caller may change the computer's tasks: its token is elevated.
func admin() bool { return windows.GetCurrentProcessToken().IsElevated() }
