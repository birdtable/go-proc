package kernel

import (
	"strconv"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the running version is ntdll's RtlGetVersion, called through x/sys alone
)

// read asks RtlGetVersion, which always succeeds.
func read() (Kernel, error) {
	v := windows.RtlGetVersion()
	release := strconv.FormatUint(uint64(v.MajorVersion), 10) + "." + strconv.FormatUint(uint64(v.MinorVersion), 10) + "." + strconv.FormatUint(uint64(v.BuildNumber), 10)
	return Kernel{Release: release, Version: windows.UTF16ToString(v.CsdVersion[:])}, nil
}
