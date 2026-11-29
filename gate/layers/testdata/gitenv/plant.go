// Package gitenv is a planted gitenv: its one import of the module that the row does not allow is red,
// and so is go-files, which gitrun alone imports.
package gitenv

import (
	_ "github.com/birdtable/go-files/confine" // want files-gitrun
	_ "github.com/birdtable/go-proc/proc"     // want layers-gitenv
)
