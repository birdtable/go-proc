//go:build unix && !linux && !darwin

package proc

// endTreeModes has no mode here: EndTree ends nothing on this Unix.
func endTreeModes(string, []string) (int, bool) { return 0, false }

// foreModes has no mode here: Foreground starts nothing on a Unix whose start times are not read.
func foreModes(string, []string) (int, bool) { return 0, false }
