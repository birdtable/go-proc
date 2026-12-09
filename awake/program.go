//go:build linux || windows

package awake

import (
	"os"
	"path/filepath"
)

// program is the base name of this process's program, to name the hold to the system.
func program() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Base(exe)
	}
	if len(os.Args) > 0 && os.Args[0] != "" {
		return filepath.Base(os.Args[0])
	}
	return "go-proc"
}
