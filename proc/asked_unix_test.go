//go:build linux || darwin

package proc

import (
	"errors"
	"os"
	"slices"
	"strconv"
	"syscall" //nolint:depguard // arch.ports.23: the rows plant and read kill's own errors and signals, which package os does not name
	"testing"
	"time"
)

// groupOver is the group Run would make of c, already started, with no grace and no drain, whose sender
// records and sends nothing (recorded), and whose ask is ask.
func groupOver(t *testing.T, c *process, ask func(int) (bool, error)) (*group, *[]sent) {
	t.Helper()
	g, err := grouped(c, 0, 0, Limits{}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	signal, all := recorded()
	g.signal, g.ask = signal, ask
	return g, all
}

// holding starts a program that runs until this test ends it, as unnamedLeader does, and ends and reaps
// it at the test's end. The pid is its own until then, as nothing else reaps it.
func holding(t *testing.T) *process {
	t.Helper()
	c := unnamedLeader(t, "hold-while", strconv.Itoa(os.Getpid()))
	t.Cleanup(func() { reap(c) })
	return c
}

// TestAProgramReapedAsItExitsIsSentNothingByItsRun: a helper that ignores SIGCHLD starts a program that
// exits at once as a run's, and ends the run once the kernel has reaped it: nothing is sent by its
// number, Left is true, and the run has an error. The helper's sender counts and sends nothing.
//
// What it costs when this fails: Run, in a caller that ignores SIGCHLD, stops and kills whichever
// process group has taken the number of a program that has exited.
func TestAProgramReapedAsItExitsIsSentNothingByItsRun(t *testing.T) {
	t.Parallel()
	res, err := Run(t.Context(), helperCmd(t, "run-ignored"))
	if want := "sends 0 left true failed true\n"; err != nil || string(res.Stdout) != want {
		t.Errorf("the end of a run whose program the kernel reaped, in a helper: %v, stdout %q, stderr %q, want %q", err, res.Stdout, res.Stderr, want)
	}
}

// TestARunSendsNothingByItsProgramsNumberAfterANo: the ask is planted: yes, no, and yes again. The
// group is sent the SIGTERM the yes was for. At the kill, the no's, it is sent nothing, and the member
// the snapshot holds is sent SIGKILL by its own pid. The stop after it sends nothing and does not take
// the later yes: the no is kept.
//
// What it costs when this fails: a run kills a group that has taken its program's number between two of
// its signals, or leaves running a member it had read and could still end by its pid and start time.
func TestARunSendsNothingByItsProgramsNumberAfterANo(t *testing.T) {
	t.Parallel()
	leader := holding(t)
	pid := leader.Process.Pid
	member := &process{Path: leader.Path, Args: leader.Args, SysProcAttr: &syscall.SysProcAttr{Setpgid: true, Pgid: pid}}
	if err := startTestProcess(member); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reap(member) })
	var e tabEntry
	if err := withProcs(func(r procRoot) (err error) { e, err = processEntry(r, member.Process.Pid); return err }); err != nil {
		t.Fatal(err)
	}
	g, all := groupOver(t, leader, asked(true, false, true))
	g.nested, g.ownGroup = map[int]uint64{member.Process.Pid: e.born}, map[int]bool{member.Process.Pid: true}
	g.mu.Lock()
	term := g.signalled(sigTerm)
	g.mu.Unlock()
	kill, stop := g.kill(), g.stop()
	if term != nil || !errors.Is(kill, os.ErrProcessDone) || !errors.Is(stop, errReaped) {
		t.Errorf("the SIGTERM, the kill and the stop: %v, %v, %v, want none, os.ErrProcessDone and errReaped", term, kill, stop)
	}
	if want := []sent{{-pid, sigTerm}, {member.Process.Pid, syscall.SIGKILL}}; !slices.Equal(*all, want) {
		t.Errorf("the run of program %d sent %v, want %v", pid, *all, want)
	}
}

// TestARunStopsAndKillsAGroupWhoseLeaderIsNotReaped: a program that has exited and is not reaped has its
// group sent SIGSTOP and then SIGKILL, and is then reaped with its own exit and Left false, by the
// real ask; and with none, as on a system that cannot ask.
//
// What it costs when this fails: a run leaves running what its program started, on every system or on
// those that cannot ask, where it would then end nothing at its Timeout either.
func TestARunStopsAndKillsAGroupWhoseLeaderIsNotReaped(t *testing.T) {
	t.Parallel()
	for name, ask := range map[string]func(int) (bool, error){"asked": stillChild, "a system that cannot ask": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := unnamedLeader(t, "exit-code", "0")
			pid := c.Process.Pid
			if err := exited(pid); err != nil {
				t.Fatal(err)
			}
			g, all := groupOver(t, c, ask)
			var killed, waited error
			within(t, "the group's wait", func() { killed, waited = g.wait() })
			if gone(killed) != nil || waited != nil || g.leftOver() {
				t.Errorf("the run's end: %v, %v, Left %t, want no error and false", killed, waited, g.leftOver())
			}
			if want := []sent{{-pid, syscall.SIGSTOP}, {-pid, syscall.SIGKILL}}; len(*all) < 2 || !slices.Equal((*all)[:2], want) {
				t.Errorf("the group was sent %v, want %v first", *all, want)
			}
		})
	}
}

// TestARunKeepsNoTreeReadUnderANumberNoLongerItsPrograms: the process at the run's number has a child,
// and the ask is planted. A no keeps nothing of the read, an empty snapshot and not none, so the kill
// sends nothing at all; it is asked while the read is held, not before it. A yes, the control, keeps the
// child, and the kill sends it SIGKILL.
//
// What it costs when this fails: a run ends the children of a process that took its program's number,
// each by its own pid and start time, which match.
func TestARunKeepsNoTreeReadUnderANumberNoLongerItsPrograms(t *testing.T) {
	t.Parallel()
	for _, is := range []bool{false, true} {
		t.Run(strconv.FormatBool(is), func(t *testing.T) {
			t.Parallel()
			parent, child, _ := parentOf(t, "hold-while")
			reading, first := false, true
			g, all := groupOver(t, parent, func(int) (bool, error) {
				if first && !reading {
					t.Error("the first ask came before the read of the processes, want it within")
				}
				first = false
				return is, nil
			})
			g.useProcs(func(act func(procRoot) error) error {
				reading = true
				defer func() { reading = false }()
				return withProcs(act)
			}, nil)
			if err := g.kill(); gone(err) != nil {
				t.Errorf("the kill: %v, want no error", err)
			}
			if _, kept := g.nested[child]; g.nested == nil || kept != is || !is && len(g.nested) != 0 {
				t.Errorf("the snapshot is %v, nil %t, want the child %d in it: %t, and never nil", g.nested, g.nested == nil, child, is)
			}
			if got := slices.Contains(*all, sent{child, syscall.SIGKILL}); got != is || !is && len(*all) != 0 {
				t.Errorf("the kill sent %v, want the child %d killed: %t, and with a no nothing sent", *all, child, is)
			}
		})
	}
}

// errAsk is a planted ask's failure.
var errAsk = errors.New("the test's ask fails")

// TestARunThatCannotAskAfterItsProgramReturnsWithinItsBound: the ask fails, planted, and the program runs
// on. Once the run is cut, and where its wait for the program's exit fails as well, uncut, the end comes
// back with errUnkillable, Left true and the ask's error, and the run itself sends nothing. The
// program still runs then, and its reap is left to a goroutine.
//
// What it costs when this fails: Run never returns, past its Timeout too, waiting for a program that it
// sent nothing; or it signals a number it could not tell to be its program's.
func TestARunThatCannotAskAfterItsProgramReturnsWithinItsBound(t *testing.T) {
	t.Parallel()
	for _, cut := range []bool{true, false} {
		t.Run("cut "+strconv.FormatBool(cut), func(t *testing.T) {
			t.Parallel()
			c := unnamedLeader(t, "hold-while", strconv.Itoa(os.Getpid()))
			pid := c.Process.Pid
			// The program holds until this kill. Had it ended before, its pid could be another's, so this asks.
			t.Cleanup(func() {
				if is, err := stillChild(pid); !is || err != nil {
					t.Errorf("the program %d is still this process's child: %t, %v, want true; it was sent nothing", pid, is, err)
					return
				}
				if err := signalPid(syscall.Kill, pid, syscall.SIGKILL); err != nil {
					t.Errorf("killing the program %d this test started: %v", pid, err)
					return
				}
				if err := reapedElsewhere(pid); err != nil {
					t.Error(err)
				}
			})
			g, all := groupOver(t, c, func(int) (bool, error) { return false, errAsk })
			if cut {
				if err := g.cancel(); gone(err) != nil {
					t.Errorf("the cancel: %v, want no error of its own", err)
				}
			} else {
				g.exited = func(int) error { return syscall.EMFILE }
			}
			var killed error
			within(t, "the group's wait", func() { killed, _ = g.wait() })
			if !errors.Is(killed, errUnkillable) || !errors.Is(g.nestedFault(), errAsk) || !g.leftOver() || len(*all) != 0 {
				t.Errorf("the run's end: %v, fault %v, Left %t, sends %v; want errUnkillable, the ask's error, true and none", killed, g.nestedFault(), g.leftOver(), *all)
			}
			if is, err := stillChild(pid); !is || err != nil {
				t.Errorf("the program is still this process's child: %t, %v, want true", is, err)
			}
		})
	}
}

// TestARunsGraceEndKillsAGroupItCouldNotAskAfterAtFirst: with a Grace, an ask that fails at the
// cancel withholds the SIGTERM, and the SIGKILL still comes once the Grace is gone, sent as the ask says
// yes by then. The cancel asks twice, for its read of the tree and for its SIGTERM.
//
// What it costs when this fails: one failed ask leaves a run's whole tree running past its Timeout.
func TestARunsGraceEndKillsAGroupItCouldNotAskAfterAtFirst(t *testing.T) {
	t.Parallel()
	c := holding(t)
	asks := 0
	g, all := groupOver(t, c, func(int) (bool, error) {
		if asks++; asks <= 2 {
			return false, errAsk
		}
		return true, nil
	})
	g.grace = time.Millisecond
	if err := g.cancel(); err != nil {
		t.Fatalf("the cancel: %v, want none", err)
	}
	within(t, "the kill after the Grace", func() { <-g.fired })
	if want := (sent{-c.Process.Pid, syscall.SIGKILL}); len(*all) == 0 || (*all)[0] != want {
		t.Errorf("the group was sent %v, want %v first", *all, want)
	}
	if !errors.Is(g.nestedFault(), errAsk) {
		t.Errorf("the run's fault: %v, want the failed ask", g.nestedFault())
	}
}

// TestForegroundPassesNoSignalToAGroupNoLongerItsPrograms: Foreground's wait for a program that runs on is
// handed one signal, its ask planted and its sender recording. A yes, the control, sends the signal to
// the program's group once; a no sends nothing and is no error; an ask that fails with EPERM, which a
// send is let fail with, sends nothing and is the wait's error. The test then kills the program, and the
// wait ends.
//
// What it costs when this fails: a Ctrl+C or a SIGTERM passed on, in a caller that ignores SIGCHLD, goes
// to whichever process group has taken the number of a program that has exited.
func TestForegroundPassesNoSignalToAGroupNoLongerItsPrograms(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		is    bool
		err   error
		sends int
	}{"yes": {true, nil, 1}, "no": {false, nil, 0}, "failed": {false, syscall.EPERM, 0}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			leader := holding(t)
			pid := leader.Process.Pid
			signal, all := recorded()
			ref := foreRef{pid: pid, kill: signal, ask: func(int) (bool, error) { return c.is, c.err }, missed: &endMissed{}}
			sigs := make(chan os.Signal)
			var cut, err error
			var ended bool
			within(t, "Foreground's wait", func() {
				done := make(chan struct{})
				go func() {
					defer close(done)
					cut, err, ended = foreWait(t.Context(), 0, 0, ref, sigs)
				}()
				sigs <- sigTerm // unbuffered: the wait has it before the program is killed
				if e := signalPid(syscall.Kill, pid, syscall.SIGKILL); e != nil {
					t.Errorf("killing the program %d this test started: %v", pid, e)
				}
				<-done
			})
			if cut != nil || !ended || !errors.Is(err, c.err) {
				t.Errorf("the wait: cut %v, error %v, ended %t; want none, %v and true", cut, err, ended, c.err)
			}
			if want := slices.Repeat([]sent{{-pid, sigTerm}}, c.sends); !slices.Equal(*all, want) {
				t.Errorf("the wait sent %v, want %v", *all, want)
			}
		})
	}
}
