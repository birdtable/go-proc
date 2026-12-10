//go:build unix && !linux && !darwin

package proc

import "syscall"

// ownPriority is this process's nice, which these systems keep per process.
func ownPriority() (int, error) { return syscall.Getpriority(syscall.PRIO_PROCESS, 0) }
