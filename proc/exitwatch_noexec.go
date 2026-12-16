//go:build !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package proc

// execWindow is false: Linux's /proc/<pid>/stat and Windows's handle stay while an exec runs.
func execWindow(int) bool { return false }
