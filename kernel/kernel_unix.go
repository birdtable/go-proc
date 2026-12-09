//go:build unix

package kernel

import (
	"fmt"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the release and version are uname(2)'s, which x/sys gives with no file read and no program run
)

// read asks uname(2).
func read() (Kernel, error) {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return Kernel{}, fmt.Errorf("uname: %w", err)
	}
	return Kernel{Release: unix.ByteSliceToString(u.Release[:]), Version: unix.ByteSliceToString(u.Version[:])}, nil
}
