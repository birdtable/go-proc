//go:build !linux

package kernel

// wsl is false: no process here runs under a Linux kernel, so none is under WSL.
func wsl() (bool, error) {
	return false, nil
}
