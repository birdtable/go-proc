//go:build !windows

package proc

import "os"

// Elevated says whether this process runs with the system's full rights: its effective user id is 0
// (root) on Linux, macOS and the other Unix systems. On Windows it is whether Windows reads the
// process's token as elevated, which is not whether its account is in Administrators.
func Elevated() bool { return os.Geteuid() == 0 } //nolint:forbidigo // arch.ports.24: proc is the platform library that answers whether this process runs as root
