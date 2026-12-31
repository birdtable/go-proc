package proc_test

import (
	_ "github.com/birdtable/go-proc/internal/homevars"
	_ "github.com/birdtable/go-proc/internal/systemd"
	_ "github.com/birdtable/go-proc/proc"
	_ "github.com/birdtable/go-proc/sandbox" // want layers-proc-tests
)
