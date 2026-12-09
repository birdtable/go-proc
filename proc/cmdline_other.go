//go:build !darwin && !linux && !windows

package proc

// cmdlines reads nothing here: Cmdlines refuses first.
func cmdlines() ([]Cmdline, error) { return nil, errNoTable }
