//go:build !linux && !windows && !darwin

package proc

// holdStart holds pid by its Born; Attach refuses here before it is called, as no figure is read.
func holdStart(pid int) (startHold, error) { return holdByBorn(pid, StartOf) }
