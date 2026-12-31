//go:build unix && !linux

package proc

// leaveUnit is Detached.LeaveUnitBy, which changes nothing here: no systemd runs this system, so the
// field is not looked at and the start is any other's.
func leaveUnit(*process, Detached, procRoot, string, detachSeams) (Tree, bool, error) {
	return Tree{}, false, nil
}
