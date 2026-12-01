//go:build !windows

package service

import "os"

// admin says whether the caller may change the computer's units: it runs as root.
func admin() bool { return os.Geteuid() == 0 }
