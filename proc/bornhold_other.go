//go:build !windows

package proc

// bornHold holds a process by its start, as start reads it, and holds nothing open.
type bornHold struct {
	pid   int
	born  Born
	start func(int) (Born, error)
}

// holdByBorn reads pid's start by start, which is the error where it fails.
func holdByBorn(pid int, start func(int) (Born, error)) (startHold, error) { //nolint:iface // opaque: holdStart's startHold, which on Linux is a pidfd or a start
	b, err := start(pid)
	if err != nil {
		return nil, err
	}
	return bornHold{pid: pid, born: b, start: start}, nil
}

func (b bornHold) still() bool {
	n, err := b.start(b.pid)
	return err == nil && n.Equal(b.born)
}

func (bornHold) release() error { return nil }
