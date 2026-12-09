//go:build windows

package proc

import (
	"os"
	"syscall" //nolint:depguard // arch.ports.23: the SIGTERM Go raises for the console's close, logoff and shutdown events, which package os does not name
)

// stopSignals is what asks this process to stop here, which StopContext heeds: os.Interrupt, which
// Go raises for Ctrl+C and Ctrl+Break, and syscall.SIGTERM, which it raises for the console's
// close, logoff and shutdown events.
func stopSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM} //nolint:forbidigo // go.concurrency.4: StopContext is the stop the rule names, so it names SIGTERM itself
}
