package service_test

import (
	_ "github.com/birdtable/go-proc/internal/systemd"
	_ "github.com/birdtable/go-proc/load" // want layers-service-tests
	_ "github.com/birdtable/go-proc/proc"
	_ "github.com/birdtable/go-proc/service"
)
