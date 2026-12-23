package awake_test

import (
	_ "github.com/birdtable/go-proc/awake"
	_ "github.com/birdtable/go-proc/internal/systemd"
	_ "github.com/birdtable/go-proc/load" // want layers-awake-tests
	_ "github.com/birdtable/go-proc/proc"
)
