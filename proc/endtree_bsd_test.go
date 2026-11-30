//go:build unix && !linux && !darwin

package proc

// endTreeModes has no mode here: EndTree ends nothing on this Unix.
func endTreeModes(string, []string) (int, bool) { return 0, false }
