// Package awake is a planted awake: its one import of the module that the row does not allow is red.
package awake

import (
	_ "github.com/birdtable/go-proc/internal/systemd"
	_ "github.com/birdtable/go-proc/load" // want layers-awake
	_ "github.com/birdtable/go-proc/proc"
)
