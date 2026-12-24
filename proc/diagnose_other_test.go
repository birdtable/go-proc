//go:build unix && !darwin

package proc

// groupState lists nothing here: the listing with states is macOS's (diagnose_darwin_test.go), where a
// kill of a group can miss a process.
func groupState(int) string { return "  not listed on this system" }
