//go:build !darwin && !dragonfly && !freebsd && !netbsd && !openbsd

package proc

// execWindow is false: on Linux a process's /proc/<pid>/stat stays while its exec runs, and on
// Windows its handle opens while it runs; every other system but macOS refuses WatchExits.
func execWindow(int) bool { return false }
