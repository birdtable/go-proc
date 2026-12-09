// Package kernel is a planted kernel: its one import of the module that the row does not allow is
// red. Its operating-system imports are os-host's and no-os-packages', both over every file, so an
// import of one is red twice and is not planted.
package kernel

import (
	_ "github.com/birdtable/go-proc/proc" // want layers-kernel
)
