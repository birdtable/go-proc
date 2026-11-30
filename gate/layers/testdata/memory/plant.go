// Package memory is a planted memory: its one import of the module that the row does not allow is
// red, and so are a procfs package that is not procfs itself and an x/sys package that is not unix,
// which os-host-memory keeps out as it lets procfs and x/sys/unix in.
package memory

import (
	_ "github.com/birdtable/go-proc/proc" // want layers-memory
	_ "github.com/prometheus/procfs"
	_ "github.com/prometheus/procfs/bcache" // want os-host-memory
	_ "golang.org/x/sys/cpu"                // want os-host-memory
	_ "golang.org/x/sys/unix"
)
