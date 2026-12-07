// Package load is a planted load: its one import of the module that the row does not allow is red,
// and so is procfs, which os-host-procfs denies to every file.
package load

import (
	_ "github.com/birdtable/go-proc/proc" // want layers-load
	_ "github.com/prometheus/procfs"      // want os-host-procfs
)
