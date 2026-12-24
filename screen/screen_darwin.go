package screen

import "time"

// read asks the I/O Registry for the console's sessions, IOConsoleLocked and HIDIdleTime.
func read(within time.Duration) Reading {
	return readRegistry().reading(within)
}
