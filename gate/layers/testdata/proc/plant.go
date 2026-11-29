// Package proc is a planted proc: its one import of the module that the row does not allow is red, and
// so is go-files, which gitrun alone imports.
package proc

import (
	_ "github.com/birdtable/go-files/confine" // want files-gitrun
	_ "github.com/birdtable/go-proc/internal/homevars"
	_ "github.com/birdtable/go-proc/load" // want layers-proc
)
