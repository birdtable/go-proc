//go:build unix && !linux

package proc

// leaveUnit is Detached.LeaveUnit and LeaveUnitBy, which change nothing here: no systemd runs this system,
// so neither is looked at and the start is any other's.
func leaveUnit(*process, Detached, procRoot, string, detachSeams) (Tree, bool, error) {
	return Tree{}, false, nil
}
