package proc

import (
	"errors"
	"syscall" //nolint:depguard // arch.ports.23: the rows plant and read kill's own errors and signals, which package os does not name
	"testing"
)

// TestAGroupWhoseKillMissedALiveProcessIsKilledAgain: a group's SIGKILL answered EPERM is not the end
// while the group holds a live process that takes a signal: the group is killed again, whether that
// EPERM is the first answer or follows a yes, and whether the first listing after it holds the
// process or only the second. The first kills are planted and send nothing, the later ones are real,
// and the program ends by one. A program no signal reaches, which answers a signal 0 with EPERM too, is
// sent one kill, and the answer is errDenied.
//
// What it costs when this fails: on macOS a run or a Stop whose kill lands as a process of its tree
// forks and exits answers that the tree has ended, and the new process runs on.
func TestAGroupWhoseKillMissedALiveProcessIsKilledAgain(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		planted []error // the first kills' answers, which send nothing
		late    bool    // the first listing holds no process
		denied  bool    // every signal is answered EPERM
	}{
		"at the first kill":     {planted: []error{syscall.EPERM}},
		"after a yes":           {planted: []error{nil, syscall.EPERM}},
		"in the second listing": {planted: []error{nil, syscall.EPERM}, late: true},
		"out of reach":          {denied: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pgid := holding(t).Process.Pid
			kills, lists := 0, 0
			signal := func(pid int, sig syscall.Signal) error {
				if pid == -pgid {
					kills++
				}
				switch {
				case c.denied:
					return syscall.EPERM
				case pid == -pgid && kills <= len(c.planted):
					return c.planted[kills-1]
				}
				return signalPid(syscall.Kill, pid, sig)
			}
			list := func(pgid int) ([]member, error) {
				if lists++; c.late && lists == 1 {
					return nil, nil
				}
				return groupMembers(pgid)
			}
			err := signalGroup(signal, ender().pause, pgid, syscall.SIGKILL, againBy(signal, list), nil)
			if c.denied {
				if !errors.Is(err, errDenied) || kills != 1 {
					t.Errorf("a program no signal reaches: %v after %d kills, want errDenied after 1", err, kills)
				}
				return
			}
			if err != nil {
				t.Errorf("a group whose kill missed its process: %v, want it killed", err)
			}
			if running(pgid, pgid) {
				t.Errorf("the group's process runs on after %d kills and %d listings, want it killed:\n%s", kills, lists, groupState(pgid))
			}
		})
	}
}
