//go:build !linux && !darwin

package proc

import "testing"

// pid1Owner is read on Linux and macOS alone: TestFootprintOfAnotherUsersProcessIsAnErrorNotZero
// takes its Windows row, or its row where no footprint is read, before it asks.
func pid1Owner(t *testing.T) int {
	t.Helper()
	t.Fatalf("PID 1's owner is not read on %s", hostGOOS())
	return -1
}
