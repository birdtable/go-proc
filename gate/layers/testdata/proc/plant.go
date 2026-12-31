// Package proc is a planted proc: its one import of the module that the row does not allow is red.
package proc

import (
	_ "github.com/birdtable/go-proc/internal/homevars"
	_ "github.com/birdtable/go-proc/internal/systemd"
	_ "github.com/birdtable/go-proc/load" // want layers-proc
)
