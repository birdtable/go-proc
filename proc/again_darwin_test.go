package proc

import (
	"errors"
	"syscall" //nolint:depguard // arch.ports.23: the rows plant and read kill's own errors and signals, which package os does not name
	"testing"
	"time"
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

// TestAGroupKilledByMemberIsNotGoneWhileItHoldsALiveProcess: killMembers, Stop's kill once the leader
// is reaped, asks the group by a signal 0. Answered EPERM while the group holds a live process that
// takes a signal, in the first listing after it or only in the second, it is not the end: the process
// is killed by its pid. The first ask's answer is planted, all else is real, and the group's one
// program is this test's own unreaped child, so its pid stays its own.
//
// What it costs when this fails: on macOS a Stop whose leader is reaped as it kills answers that the
// tree has ended, and a process forked in that moment runs on.
func TestAGroupKilledByMemberIsNotGoneWhileItHoldsALiveProcess(t *testing.T) {
	t.Parallel()
	for name, late := range map[string]bool{"in the first listing": false, "in the second listing": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pgid := holding(t).Process.Pid
			asks, lists := 0, 0
			k := ender()
			k.signal = func(pid int, sig syscall.Signal) error {
				if pid == -pgid {
					if asks++; asks == 1 {
						return syscall.EPERM
					}
				}
				return signalPid(syscall.Kill, pid, sig)
			}
			k.lists = func(pgid int) ([]member, error) {
				if lists++; late && lists == 1 {
					return nil, nil
				}
				return groupMembers(pgid)
			}
			if err := killMembers(procRoot{}, pgid, k); err != nil {
				t.Errorf("a group whose ask missed its process, killed by member: %v, want it killed", err)
			}
			if running(pgid, pgid) {
				t.Errorf("the group's process runs on after %d asks and %d listings, want it killed:\n%s", asks, lists, groupState(pgid))
			}
		})
	}
}

// TestTheReaperOfAGroupOfAnExitedProcessGoesOnToItsBound: the reaper, with the system's own shell and
// kill, is given the group of a live program that nobody reaps. It kills the program, whose zombie
// keeps the group, and goes on for the 5s its 600 kills take at least. So what macOS says of a group
// in which a kill finds no live process is read as a group still there. The zombie holds the number
// until the reaper is over.
//
// What it costs when this fails: the reaper ends at the first kill that finds no live process, and a
// process forked as that kill went runs on once the caller is dead.
func TestTheReaperOfAGroupOfAnExitedProcessGoesOnToItsBound(t *testing.T) {
	t.Parallel()
	pgid := holding(t).Process.Pid
	took := reaperTook(t, pgid)
	if running(pgid, pgid) {
		t.Errorf("the group's program runs on after its reaper is over, want it killed:\n%s", groupState(pgid))
	}
	if took < 5*time.Second {
		t.Errorf("the reaper of a group of an exited process was over after %v, want its 600 kills, 5s at least", took)
	}
}
