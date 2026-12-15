//go:build !windows

package awake

import "testing"

// keep does nothing here: a pid is not kept from reuse by a handle, and the row's helper is
// reaped by its run before the row asks.
func keep(*testing.T, int) {}

// whose is "": a pid's process is named on Windows alone, where OpenProcess may open a pid a row
// expects no process to have.
func whose(int) string { return "" }
