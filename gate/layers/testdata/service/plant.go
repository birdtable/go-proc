// Package service is a planted service: its one import of the module that the row does not allow is red.
package service

import (
	_ "github.com/birdtable/go-proc/internal/systemd"
	_ "github.com/birdtable/go-proc/load" // want layers-service
	_ "github.com/birdtable/go-proc/proc"
)
