//go:build unix

package proc

import (
	"os"
	"syscall" //nolint:depguard // arch.ports.23: SIGTERM and SIGHUP, which package os does not name
)

// stopSignals is what asks this process to stop here, which StopContext heeds: SIGINT, SIGTERM and
// SIGHUP. Foreground's default Forward is these and SIGQUIT (foreSignals).
func stopSignals() []os.Signal {
	return []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} //nolint:forbidigo // go.concurrency.4: StopContext is the stop the rule names, so it names SIGTERM itself
}
