//go:build unix

package proc

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"
)

// errDenied is a group's first answer of EPERM: its processes have exited
// unreaped, as macOS answers, which is a group gone, or one of them changed its
// user and no signal from here reaches it. It wraps os.ErrProcessDone.
var errDenied = fmt.Errorf("the process group answered EPERM: %w, or a process of it changed its user", os.ErrProcessDone)

// errSignalPid is a signal to a pid that is not one process or one process group the package may
// have started: below 2 by its size, where 0 is the caller's own group, 1 is init and -1 is every
// process the caller may signal, or wider than a pid_t, of which the kernel reads only the low 32
// bits, any of those among them. Nothing is sent.
var errSignalPid = errors.New("proc: a signal to a pid below 2 by its size, or wider than a pid_t, is refused, since 0 names the caller's own process group, 1 init and -1 every process it may signal; nothing was sent")

// errReaped and errUnasked are why signalled sent the group nothing, or nothing more: the leader is no
// child of this process any more, so its pid and its group's id may be another's, or that could not be
// asked. Neither is os.ErrProcessDone, which says the group is gone: this one may run on.
var (
	errReaped  = errors.New("the program was reaped elsewhere, so its process group was sent nothing more")
	errUnasked = errors.New("whether the program's pid is still its own could not be asked, so its process group was sent nothing more")
)

// unsent is whether err is errReaped or errUnasked.
func unsent(err error) bool { return errors.Is(err, errReaped) || errors.Is(err, errUnasked) }

// endOnce is err, or os.ErrProcessDone where the group was sent nothing: the run's error for it is the
// wait's, which finds no child, or the failed ask's (nestedFault), and is not said twice.
func endOnce(err error) error {
	if unsent(err) {
		return os.ErrProcessDone
	}
	return err
}

// signalPid sends sig by signal to pid, a process when above 0 and the process group -pid when below,
// once pidRefused passes it, and otherwise sends nothing. Every signal the package sends on Unix goes
// by it, and every one its tests send, which TestEverySignalOnUnixGoesBySignalPid holds.
func signalPid(signal func(pid int, sig syscall.Signal) error, pid int, sig syscall.Signal) error {
	if err := pidRefused(pid); err != nil {
		return err
	}
	return signal(pid, sig)
}

// pidRefused is why pid names no single process or process group a signal may go to, or nil.
func pidRefused(pid int) error {
	if pid > -2 && pid < 2 || pid > math.MaxInt32 || pid < -math.MaxInt32 {
		return fmt.Errorf("%w: pid %d", errSignalPid, pid)
	}
	return nil
}

// killTries is how many times a group is killed, where killAgain says so,
// before a live process still in it is an error, and killPause the pause
// between two kills: at least five seconds for the killed to exit.
const (
	killTries = 5000
	killPause = time.Millisecond
)

// A group is a member's process group: its leader, the process run starts, and every process the
// leader starts. The group is killed only while its leader is not yet reaped. Until then the
// leader's pid, and so the group's, is the member's own. Once the leader is reaped, the pid is
// free, may lead another group, and a kill of the old group would reach that one instead. Run reaps it
// only after the last kill, but where this process ignores SIGCHLD the kernel reaps it as it exits,
// and another wait of this process may too, so ask is asked before each send (ours).
type group struct {
	cmd *process
	// tree, when not nil, is the run's cgroup on Linux, which says whether the tree passed its limit.
	tree *runCgroup
	// signal is syscall.Kill; a test of the package counts the kills.
	signal func(pid int, sig syscall.Signal) error
	// ask is whether the leader is still this process's unreaped child: leaderAsk's, nil on a system
	// that cannot ask, where each send goes unasked. A test of the package gives its own.
	ask func(pid int) (bool, error)
	// reaped is set once ask says no, and is then the answer for good. askErr is the first ask that
	// failed. withheld is whether the last signal of the group was not sent, or not to its end, for
	// either (ours).
	reaped   bool
	askErr   error
	withheld bool
	// list is groupMembers, each listing of the group an end makes; a test of the package adds to one.
	list func(pgid int) ([]member, error)
	// exited is the wait for the leader's exit that leaves it unreaped; a
	// test of the package gives a group one that refuses.
	exited func(pid int) error
	// exitedNow asks, without waiting, whether the leader has exited, leaving it unreaped: end
	// asks it once bound is past, as exited's answer may not have come by then, and takes that
	// answer when it says so. A test of the package gives a group one that notes the asking.
	exitedNow func(pid int) (bool, error)
	// bound is how long the wait for the leader's exit goes on once a kill finds the group out of
	// its reach: Grace and the run's Drain. A test of the package gives a group a shorter one.
	bound time.Duration
	// gap, in a test of the package, runs between the listing of the group and the reading of each
	// process it lists, on Linux (groupLeft), and between the listing before the stop and the stop
	// on macOS (frozenLeft).
	gap func()
	// unreached is closed once the first signal of a cancel or a kill is answered EPERM: every
	// process of the group has exited unreaped (macOS), or one changed its user, and no signal
	// from here reaches it; or once one was not sent, as ask failed. told is whether it is closed.
	unreached chan struct{}
	told      bool
	// pause is the wait between two kills of the group, a sleep of killPause;
	// a test of the package gives a group one that counts.
	pause func()
	// grace is how long the group has between the SIGTERM of a cancel and its
	// SIGKILL; zero sends no SIGTERM.
	grace time.Duration
	mu    sync.Mutex
	// ended is set once the group is stopped, before the leader is reaped:
	// a kill after it signals nothing.
	ended bool
	// cut is set once a cancel signals the group.
	cut bool
	// late is the SIGKILL a cancel with a grace leaves for later, fired
	// closed once it has run, and lateErr how it went, read only after fired.
	late    *time.Timer
	fired   chan struct{}
	lateErr error
	// left is whether the group held a process other than its leader once the leader had exited,
	// read by frozenLeft before the group is stopped; true when the wait for the exit failed, and
	// when the group was found out of a signal's reach past bound.
	left bool
	// seen is every process a listing before one of the group's signals held, the leader aside.
	seen []int
	// nested is every process descended from the leader, by pid and start time, read at the run's kill
	// before its first signal (snapNested) and again before each SIGKILL (growNested), ownGroup which
	// of them are of the run's own group, born the leader's start time, killing whether a kill has
	// fired, nestedErr how reading and signalling them went, unread the failed read of each the last
	// send could not read, so sent nothing, and procs and entry a test's stand-in reads of the proc
	// mount and of one process (useProcs). nil nested is a run not killed, or a read that failed.
	nested    map[int]uint64
	ownGroup  map[int]bool
	born      uint64
	killing   bool
	nestedErr error
	unread    map[int]error
	procs     func(func(procRoot) error) error
	entry     entryRead
	// wantParent is a run with EndWithParent, reaper the reaper's program, parent its lifeline once
	// the leader has started (start), parentErr how handing the reaper the group went, and
	// parentLost how letting it go went (wait). beforeGive, in a test of the package, is handed the
	// reaper's pid before the group is (seams.beforeGive).
	wantParent bool
	reaper     []string
	beforeGive func(reaper int)
	parent     *lifeline
	parentErr  error
	parentLost error
}

// leaderPid is the pid of the group's leader, and whether there is one: the process run started,
// once it has.
func (g *group) leaderPid() (int, bool) {
	if g.cmd.Process == nil {
		return 0, false
	}
	return g.cmd.Process.Pid, true
}

// grouped starts cmd as the leader of a process group of its own, and makes the context's end end
// the whole group, not the leader alone: SIGTERM, and SIGKILL grace later, or at once with no
// grace. A group holds no limit: Run refused one this system does not hold, and Linux's TreeMemory
// is the run's cgroup's (inCgroup). drain is the run's Drain, which with grace bounds the wait for
// a leader no signal reaches. With noTerminal, a run without Terminal, cmd leads a session of its
// own, with no controlling terminal, and so a group of its own too, whose id is its pid as with
// Setpgid: setsid makes both. Setpgid is not set with it, as setsid fails in a group's leader.
func grouped(cmd *process, grace, drain time.Duration, _ Limits, _ func(), noTerminal bool) (*group, error) {
	g := &group{
		cmd: cmd, signal: syscall.Kill, ask: leaderAsk(), list: groupMembers, exited: exited, exitedNow: exitedNow, pause: func() { time.Sleep(killPause) }, grace: grace,
		bound: grace + drain, unreached: make(chan struct{}),
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: !noTerminal, Setsid: noTerminal}
	cmd.Cancel = g.cancel
	return g, nil
}

// allowBreakaway does nothing: there is no job here for a process to leave.
func (*group) allowBreakaway(bool) error { return nil }

// holdParent has the run end its whole group when the caller dies, where want, reaper being the
// reaper's program and its arguments, reaperArgv's when empty, and beforeGive a test's hook or nil
// (seams).
func (g *group) holdParent(want bool, reaper []string, beforeGive func(reaper int)) {
	g.wantParent, g.reaper, g.beforeGive = want, reaper, beforeGive
	if len(g.reaper) == 0 {
		g.reaper = reaperArgv()
	}
}

// start starts the child; exec watches the context the child's exec.Cmd was made with. A run with
// EndWithParent starts its reaper first, so the leader is never without one, then hands it the
// leader's group: a reaper that cannot start refuses the run, a leader that cannot start lets the
// reaper go with no group to kill, and a reaper gone before it has the group ends the run's group
// at once, by the run's own kill, before Run waits on it.
func (g *group) start(context.Context) error {
	var l *lifeline
	if g.wantParent {
		var err error
		if l, err = newLifeline(g.reaper, false); err != nil {
			return err
		}
	}
	if err := startFault(g.cmd, g.cmd.Start()); err != nil {
		return l.startFailed(err)
	}
	if l == nil {
		return nil
	}
	g.parent = l
	if g.beforeGive != nil {
		g.beforeGive(l.reaper.Process.Pid)
	}
	if err := l.give(g.cmd.Process.Pid); err != nil {
		g.parentErr = errors.Join(err, gone(g.kill()), l.release(false))
	}
	return nil
}

// heldParent is why the reaper of a run with EndWithParent was not handed the leader's group, or
// nil: start has killed such a run's group, and Run ends it as one refused after its start.
func (g *group) heldParent() error { return g.parentErr }

// reaperLost is how letting the reaper go went once the leader had exited (wait), or nil: a reaper
// that died while the run went, killed from outside among the ways, is a run that had no reaper for
// some of it, which Run says, apart from the group's kills, which a group of exits may answer as done.
func (g *group) reaperLost() error { return g.parentLost }

// cancel is the context's end: unless the group is stopped, it sends the group
// SIGKILL, or with a grace SIGTERM, and SIGKILL once the grace is gone, after a
// SIGTERM not sent for a failed ask too. It can come at any time, even as Wait
// reaps the leader.
func (g *group) cancel() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ended {
		return os.ErrProcessDone
	}
	g.cut = true
	g.snapNested()
	if g.grace == 0 || g.late != nil {
		g.growNested()
		err := g.reached(g.signalled(syscall.SIGKILL))
		g.sendNested(false)
		return endOnce(err)
	}
	err := g.reached(g.signalled(syscall.SIGTERM))
	g.sendNested(true)
	if err != nil && !errors.Is(err, errUnasked) {
		return endOnce(err)
	}
	fired := make(chan struct{})
	g.fired = fired
	g.late = time.AfterFunc(g.grace, func() {
		defer close(fired)
		g.lateErr = g.kill()
	})
	return nil
}

// inCgroup starts the group's leader into t, the run's cgroup, which then says whether the tree passed
// its limit. No t, as every system's but Linux's, places it nowhere.
func (g *group) inCgroup(t *runCgroup) error {
	g.tree = t
	return t.place(g.cmd)
}

// limited is whether the tree passed a limit: whether the run's cgroup's own memory.max ended the
// tree, by the kernel's kill or the run's, read once the cgroup's tree had ended. A group with no
// cgroup is told nothing.
func (g *group) limited() bool { return g.tree.passedLimit() }

func (g *group) wasCut() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cut
}

// kill kills every process of the group, unless the group is stopped. It is the context's kill,
// which can come at any time, even as Wait reaps the leader.
func (g *group) kill() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ended {
		return os.ErrProcessDone
	}
	g.killing = true
	g.growNested()
	err := g.reached(g.signalled(syscall.SIGKILL))
	g.sendNested(false)
	return endOnce(err)
}

// stop kills every process of the group and ends it, so no kill after it
// reaches the pid. The caller reaps the leader only after stop. Its answer is
// signalled's own, errReaped and errUnasked among them.
func (g *group) stop() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	err := g.signalled(syscall.SIGKILL)
	g.ended = true
	return err
}

// wait ends the group, then reaps the leader: the one reap of it, and so after every kill that
// reaches its pid. A SIGKILL a cancel left for later is stopped, or waited for when it has begun.
// killed is how the group's kills went, the late SIGKILL's with them, and waited is cmd.Wait's. A
// group the end gave up on is not reaped here: killed is errUnkillable, and the leader is reaped
// when it exits by itself.
func (g *group) wait() (killed, waited error) {
	killed = g.end()
	if errors.Is(killed, errUnkillable) {
		return killed, nil
	}
	g.mu.Lock()
	late, fired := g.late, g.fired
	g.mu.Unlock()
	if late != nil && !late.Stop() {
		<-fired
		killed = errors.Join(killed, gone(g.lateErr))
	}
	// The reaper is let go before the reap, while the group's id is still the leader's.
	g.parentLost = g.parent.release(true)
	return killed, g.cmd.Wait()
}

// end waits until the leader has exited, leaves it unreaped, and stops the group. A wait that fails
// stops the group at once, the leader with it, and its refusal stands even when the group is found
// gone. Once a kill finds the group out of its reach, the wait goes on for bound at most: a group
// of exits not yet reaped answers at once. Past bound the leader is asked once more, without
// waiting, as bound may be zero and the wait's answer not yet come: for a leader that has exited,
// the wait's answer is taken, as it comes at once, and EPERM alone is never errUnkillable. One
// goroutine waits on the leader, and nothing reaps it before that wait has answered, so no wait
// asks of a pid another process may hold by then. One still running is left to run, to be reaped
// when it exits, and end is errUnkillable.
func (g *group) end() error {
	if g.cmd.Process == nil {
		return g.stop()
	}
	done := g.exiting()
	select {
	case err := <-done:
		return g.exitedThen(err)
	case <-g.unreached:
	}
	bound := time.NewTimer(g.bound)
	defer bound.Stop()
	select {
	case err := <-done:
		return g.exitedThen(err)
	case <-bound.C:
		now, err := g.exitedNow(g.cmd.Process.Pid)
		if now && err == nil {
			// done's goroutine owns the wait: its answer for a leader that has exited comes at once,
			// and the leader is reaped only after it, while its pid is still the leader's.
			return g.exitedThen(<-done)
		}
		// A group no signal reaches holds its leader at least, which runs on: a process left.
		g.left = true
		go g.reapLater(done)
		return errors.Join(errUnkillable, err)
	}
}

// exiting begins the wait for the leader's exit, which leaves it unreaped, and gives its answer.
func (g *group) exiting() <-chan error {
	done := make(chan error, 1)
	go func() { done <- g.exited(g.cmd.Process.Pid) }()
	return done
}

// exitedThen stops the group once the wait for the leader's exit is done, err
// being how it went. First it reads whether the group holds a process other
// than the leader, left unreaped, whose pid is the group's: frozenLeft. A group
// the stop was not sent to may hold one still. Where the wait failed and the ask
// did too, the leader may run on with nothing sent to it, so its reap is left to
// reapLater and the answer is errUnkillable.
func (g *group) exitedThen(err error) error {
	if err != nil {
		g.left = true
		g.growBeforeStop()
		stopped := g.stop()
		g.stopNested()
		if errors.Is(stopped, errUnasked) {
			go g.reapLater(g.exiting())
			return errors.Join(errUnkillable, err)
		}
		return errors.Join(err, gone(endOnce(stopped)))
	}
	g.left = g.frozenLeft()
	g.growBeforeStop()
	err = g.stop()
	if g.stopNested() || unsent(err) {
		g.left = true
	}
	return endOnce(err)
}

// growBeforeStop reads the tree again before the group's stop kills it, once a kill has fired
// (growNested): a member of the group ends at the stop, and a child it started in a session of its
// own is read through it only before.
func (g *group) growBeforeStop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.growNested()
}

// stopNested kills, once the group is stopped, each nested process a kill read that is still there
// (sendNested), as the group's stop kills its own, and notes whether one is still alive once endSettle
// has passed, which Left counts. A run whose kill never fired has none.
func (g *group) stopNested() bool {
	g.mu.Lock()
	g.sendNested(false)
	tree := maps.Clone(g.nested)
	g.mu.Unlock()
	return g.nestedLeft(tree)
}

// frozenLeft stops every process of the group by SIGSTOP, then lists the group, the leader aside
// (groupLeft). A listing is not one instant: on Linux /proc is listed, then each process's stat is
// read, and a process that forks and exits in between is gone at its stat, its child not listed, so
// a chain of such processes would never be seen. A stopped process neither forks nor exits until
// the kill that follows, and a fork the stop lands on is stopped with it, so the listing sees the
// group as it was frozen. The leader has exited and is not stopped. A group that answers the stop
// as gone (ESRCH), or as one no signal reaches (errDenied, as macOS answers a group of exits not
// yet reaped), is listed as it is; a stop that fails otherwise is a process left, and so is one not
// sent (ours): a group is not listed by a number that may be another's. A group with no leader, one
// never started, holds nothing.
//
// Where listsBeforeStop, on macOS, the group is listed before the stop too, and a process either
// listing holds is left: it was there once the leader had exited. A process whose exec is finishing
// as its parent exits is, for a moment after the stop lands, in no listing of the group or of every
// process, though its pid answers a kill; the listing before the stop holds it. gap,
// in a test of the package, runs between that listing and the stop.
func (g *group) frozenLeft() bool {
	if g.wasReaped() {
		return true
	}
	pid, ok := g.leaderPid()
	before := ok && listsBeforeStop && groupLeft(g.list, pid, pid, nil)
	if listsBeforeStop && g.gap != nil {
		g.gap()
	}
	if err := g.freeze(); err != nil {
		return true
	}
	return ok && (before || groupLeft(g.list, pid, pid, g.gap))
}

// freeze sends the group SIGSTOP once, unless it is stopped: a stop that finds it gone, or answered
// EPERM, is no error. It does not close unreached: a cancel's or a kill's answer does that.
func (g *group) freeze() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ended {
		return nil
	}
	err := g.signalled(syscall.SIGSTOP)
	if errors.Is(err, os.ErrProcessDone) || errors.Is(err, errDenied) {
		return nil
	}
	return err
}

// wasReaped is whether ask has said that the leader is no child of this process any more.
func (g *group) wasReaped() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.reaped
}

func (g *group) leftOver() bool { return g.left }

// heldOver is nil: no Unix reading of Left names the processes it found (Result.Held).
func (*group) heldOver() []HeldProcess { return nil }

// reapLater reaps the leader of a group end gave up on, once done says it
// exited: the group is stopped first, while the pid is still the leader's.
// Run has returned by then, and nothing reads how it went. A run with EndWithParent keeps its
// reaper until then, and lets it go before the reap.
func (g *group) reapLater(done <-chan error) {
	_ = errors.Join(<-done, gone(g.stop()), g.parent.release(true), g.cmd.Wait()) //nolint:errcheck // Run returned errUnkillable already, and has no caller left to hand this to
}

// reached is err, the answer of a cancel's or a kill's signal, with g.mu held.
// An answer of errDenied closes unreached, once, and so does errUnasked: the leader may run on, sent
// nothing. errReaped does not, as the wait for the leader's exit then answers by itself.
func (g *group) reached(err error) error {
	if (errors.Is(err, errDenied) || errors.Is(err, errUnasked)) && !g.told {
		g.told = true
		close(g.unreached)
	}
	return err
}

// signalled sends the group sig, with g.mu held. A group with no process left is done, not an error:
// macOS answers a group of exited members not yet reaped with EPERM. That first EPERM is errDenied,
// which is done too, since a process that changed its user answers so as well: end tells the two apart
// by the leader's exit. Where killAgain says so, a SIGKILL is sent again, a pause apart, until no live
// process answers, which reaches a process forked as an earlier kill landed, and an EPERM, the first
// among them, is an end only where the group is found to hold no live process the kill missed
// (missed); a group that holds one after killTries kills is an error. A SIGTERM is sent once.
// Otherwise the first kill's answer is the answer, so a group the first kill found live was killed,
// not gone. A group not sent sig, or sent no more of it, as its number may be another's, is errReaped
// or errUnasked (ours).
func (g *group) signalled(sig syscall.Signal) error {
	pid, ok := g.leaderPid()
	if !ok {
		return nil
	}
	// On macOS a process mid-exec is for a moment in no listing of the group and no kill of it reaches
	// it: while a process a listing before one of the signals held is live in the group once its exec
	// is through, the group (never the pid) is killed again, and past killTries kills the end says so,
	// whatever the group answered. The listing takes time, so it comes before the ask, not after it.
	if !g.reaped {
		g.seen = seenIn(g.list, g.seen, pid)
	}
	err := g.sendOurs(pid, sig)
	for pass := 0; sig == syscall.SIGKILL && gone(err) == nil && liveIn(g.signal, pid, g.seen); pass++ {
		if pass == killTries {
			return fmt.Errorf("the process group of member process %d still held a live process past an exec after %d kills", pid, killTries)
		}
		err = g.sendOurs(pid, sig)
	}
	return err
}

// sendOurs is signalGroup of the group pid with sig, asked before every send, the first included,
// whether pid is still the leader's (ours), and notes in withheld whether that stopped it. With g.mu
// held.
func (g *group) sendOurs(pid int, sig syscall.Signal) error {
	err := g.ours(pid)
	if err == nil {
		var why error
		err = signalGroup(g.signal, g.pause, pid, sig, againBy(g.signal, g.list), func() bool { why = g.ours(pid); return why == nil })
		if errors.Is(err, errGuardGone) {
			err = why
		}
	}
	g.withheld = unsent(err)
	return err
}

// ours is nil while pid, the leader's, is still this process's unreaped child, so no other process or
// group can have it; else errReaped, for good, or errUnasked where the ask failed, which is a no for
// this send alone. A system that cannot ask answers nil. With g.mu held.
//
// Four gaps are left. A leader the kernel reaps between the yes and the send may have its pid taken in it,
// which takes the system's whole run of pids; a later child of this process that took it is a yes too. The
// reaper of EndWithParent, another process, cannot ask: it kills the group by its number where this process
// dies after the kernel's reap and before the reaper is let go. A leader this process reaps between a yes at
// the SIGSTOP and a no at the SIGKILL leaves the members no snapshot holds stopped, with Left true. And exec's
// own last kill (prepare) asks nothing: it goes by the pid on macOS, and on a Linux where os has no pidfd.
func (g *group) ours(pid int) error {
	switch {
	case g.reaped:
		return errReaped
	case g.ask == nil:
		return nil
	}
	is, err := g.ask(pid)
	if err != nil {
		if g.askErr == nil {
			g.askErr = fmt.Errorf("proc: the program's process group was not sent a signal, and may run on: %w", err)
		}
		return errUnasked
	}
	if !is {
		g.reaped = true
		return errReaped
	}
	return nil
}

// seenIn is seen with each process list gives of group pgid, its leader aside, added once.
func seenIn(list func(pgid int) ([]member, error), seen []int, pgid int) []int {
	members, _ := list(pgid) //nolint:errcheck // a listing that fails adds nothing
	for _, m := range members {
		if m.pid != pgid && !slices.Contains(seen, m.pid) {
			seen = append(seen, m.pid)
		}
	}
	return seen
}

// errGuardGone is signalGroup's answer once still says the guard no longer holds after the first
// kill: the group was killed once, and may still have a member, which the caller kills by member.
var errGuardGone = errors.New("the guard no longer holds after the first kill")

// signalGroup sends the process group pgid sig by signal, as signalled says, pause being the wait
// between two kills. again, where not nil, has a SIGKILL sent again until none is answered yes
// (againBy), and is asked, once a kill is answered EPERM, whether the group still holds a live process
// that kill missed: while it does, the group is killed again, that EPERM the first answer or a later
// one. still, when not nil, is asked before each kill after the first: a caller that is not the
// leader's parent cannot keep the leader from being reaped and its pid taken between two kills, so
// once still says the guard no longer holds, no further kill is sent by the group, and the answer is
// errGuardGone, for the caller to go on by member. A pgid below 2 names no group the package started:
// it is refused before any signal, so nothing is sent, and below 0 it names a process, not a group.
func signalGroup(signal func(pid int, sig syscall.Signal) error, pause func(), pgid int, sig syscall.Signal, again func(pgid int) bool, still func() bool) error {
	if pgid < 2 {
		return fmt.Errorf("%w: process group %d", errSignalPid, pgid)
	}
	killed := false
	repeats := again != nil && sig == syscall.SIGKILL
	for try := 1; ; try++ {
		if try > 1 && still != nil && !still() {
			return errGuardGone
		}
		err := signalPid(signal, -pgid, sig)
		switch {
		case errors.Is(err, syscall.EPERM) && repeats && again(pgid):
			// a live process was missed: the group is killed again
		case errors.Is(err, syscall.EPERM) && !killed:
			return errDenied
		case errors.Is(err, syscall.ESRCH) && !killed:
			return os.ErrProcessDone
		case errors.Is(err, syscall.ESRCH) || errors.Is(err, syscall.EPERM):
			return nil
		case err != nil || !repeats:
			return err
		default:
			killed = true
		}
		if try == killTries {
			return fmt.Errorf("the process group of member process %d still had a live process after %d kills", pgid, killTries)
		}
		pause()
	}
}

// againBy is signalGroup's again for a group signalled by signal and listed by list: nil where one
// kill is enough (killAgain), else missed.
func againBy(signal func(pid int, sig syscall.Signal) error, list func(pgid int) ([]member, error)) func(pgid int) bool {
	if !killAgain {
		return nil
	}
	return func(pgid int) bool { return missed(signal, list, pgid) }
}

// graceHeld is whether a run's tree is sent a signal it can catch before the kill, so a Grace
// above zero is held, not refused (errNoGrace): on Unix, every run's, with Terminal or without.
func graceHeld(bool) bool { return true }

// brokenPipe is whether err is a write to a pipe no process reads any more, as a program that
// exited before it read all its stdin leaves it.
func brokenPipe(err error) bool { return errors.Is(err, syscall.EPIPE) }
