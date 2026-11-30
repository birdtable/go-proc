package contract

import (
	_ "github.com/birdtable/go-proc/gitenv"
	_ "github.com/birdtable/go-proc/gitenv/gittest" // want layers-internal/contract-tests
	_ "github.com/birdtable/go-proc/load"           // want layers-internal/contract-tests
	_ "github.com/birdtable/go-proc/proc"
)
