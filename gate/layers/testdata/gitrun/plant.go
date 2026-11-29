// Package gitrun is a planted gitrun: its one import of the module that the row does not allow is red,
// and go-files, which it alone imports, is not.
package gitrun

import (
	_ "github.com/birdtable/go-files/confine"
	_ "github.com/birdtable/go-proc/gitenv"
	_ "github.com/birdtable/go-proc/load" // want layers-gitrun
	_ "github.com/birdtable/go-proc/proc"
)
