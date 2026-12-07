//go:build !windows

package service

import "github.com/birdtable/go-proc/proc"

// admin says whether the caller may change the computer's units: it runs as root (proc.Elevated).
func admin() bool { return proc.Elevated() }
