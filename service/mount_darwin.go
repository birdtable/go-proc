package service

import (
	"errors"
	"fmt"
	"syscall" //nolint:depguard // arch.ports.23: statfs and the EINTR it ends with, which package os does not give
)

// mountKind is the kind of the file system path is on, as statfs names it: apfs, or nullfs.
func mountKind(path string) (string, error) {
	var st syscall.Statfs_t
	err := syscall.Statfs(path, &st)
	for errors.Is(err, syscall.EINTR) {
		err = syscall.Statfs(path, &st)
	}
	if err != nil {
		return "", fmt.Errorf("statfs %s: %w", path, err)
	}
	var kind []byte
	for _, c := range st.Fstypename {
		if c == 0 {
			break
		}
		kind = append(kind, byte(c)) //nolint:gosec // G115: a byte of the C string's, whose type here is int8
	}
	return string(kind), nil
}
