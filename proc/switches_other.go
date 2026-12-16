//go:build !linux && !darwin && !windows

package proc

// switchesHere is whether SwitchesOf reads this system: it does not.
const switchesHere = false

// switchesOf refuses: no call reads a process's context switches here.
func switchesOf(int) (Switches, error) { return Switches{}, errNoSwitches }
