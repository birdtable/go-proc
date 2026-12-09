// Package kernel reads the running kernel's release and version, and says whether the program runs
// under the Windows Subsystem for Linux (WSL). It reads no file and starts no program.
//
// On Linux, macOS and the other Unix systems Read asks uname(2) through golang.org/x/sys/unix, the
// call uname -r and uname -v print. On Windows it asks ntdll's RtlGetVersion through
// golang.org/x/sys/windows, which gives the version the system runs whatever the program's
// manifest says. On every other system Read returns an error that matches errors.ErrUnsupported.
//
// WSL owns the check of the kernel's name, so a caller reads no /proc path for it.
package kernel

import "strings"

// Kernel is the running kernel as the system names it.
type Kernel struct {
	// Release is uname's release on Unix, as uname -r prints it ("6.8.0-49-generic", "24.1.0"),
	// and "<major>.<minor>.<build>" on Windows ("10.0.26100").
	Release string
	// Version is uname's version on Unix, as uname -v prints it, and the service-pack string on
	// Windows, empty when there is none, as from Windows 10 on there is none.
	Version string
}

// Read reads the running kernel's release and version, each cut at the first NUL of the field
// the system fills.
func Read() (Kernel, error) {
	return read()
}

// WSL says whether the program runs under WSL. It is true only on Linux, when "microsoft" appears,
// in any case, in the release or the version of the running kernel, as Microsoft builds every WSL
// kernel: WSL1's 4.4.0-19041-Microsoft, and WSL2's -microsoft-standard-WSL2. Anywhere else it is
// false with no error: a Windows process is not under WSL. Its error is Read's.
func WSL() (bool, error) {
	return wsl()
}

// microsoft says whether k is a kernel Microsoft built, which every WSL kernel is.
func microsoft(k Kernel) bool {
	return strings.Contains(strings.ToLower(k.Release), "microsoft") ||
		strings.Contains(strings.ToLower(k.Version), "microsoft")
}
