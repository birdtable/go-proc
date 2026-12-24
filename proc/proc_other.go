//go:build !unix && !windows

package proc

import (
	"context"
	"os"
	"time"
)

// A group is nothing here: grouped refuses, and nothing is started.
type group struct{}

// grouped refuses: there is no tree to kill here.
func grouped(*process, time.Duration, time.Duration, Limits, func(), bool) (*group, error) {
	return nil, errNoTree
}

func (*group) start(context.Context) error  { return errNoTree }
func (*group) wait() (killed, waited error) { return nil, nil }
func (*group) stop() error                  { return nil }
func (*group) wasCut() bool                 { return false }
func (*group) limited() bool                { return false }
func (*group) inCgroup(*runCgroup) error    { return nil }
func (*group) leftOver() bool               { return true }
func (*group) heldOver() []HeldProcess      { return nil }

// startFailed is err as it is: Run refuses every run here, with errNoTree.
func (*runCgroup) startFailed(err error) error { return err }

// programErrno is false: nothing is started here.
func programErrno(error) bool { return false }

// graceHeld is whether a run's tree is sent a signal it can catch before the kill: none is here.
func graceHeld(bool) bool { return false }

// treeIDHere is how this system names a tree: it has none.
const treeIDHere = idNone

// detach starts nothing here: there is no tree to name.
func detach(*process, Detached, procRoot, string) (Tree, error) { return Tree{}, errNoTree }

// killer is nothing here: Stop stops nothing.
type killer struct{}

// ender is the killer Stop uses.
func ender() killer { return killer{} }

// place reads nothing here.
func place(procRoot) (string, error) { return "", nil }

// stopTree stops nothing here: there is no tree to name.
func stopTree(TreeID, killer) error { return errNoTree }

// stopAt stops nothing here.
func stopAt(TreeID, procRoot, string, killer) error { return errNoTree }

// interruptAt interrupts nothing here.
func interruptAt(TreeID, procRoot, string, killer) error { return errNoTree }

// isTerminal is false: Run refuses every run here, with errNoTree.
func isTerminal(*os.File) (bool, error) { return false, nil }

// brokenPipe is false: Run refuses every run here, with errNoTree, and copies nothing.
func brokenPipe(error) bool { return false }

// nestedFault is nil: this system's kill reads no tree of nested processes.
func (*group) nestedFault() error { return nil }

// useProcs does nothing: this system reads no proc mount at a kill.
func (*group) useProcs(func(func(procRoot) error) error, entryRead) {}

// useCountLag does nothing: this system has no job to count.
func (*group) useCountLag(int) {}

// allowBreakaway does nothing: Run refuses every run here, with errNoTree.
func (*group) allowBreakaway(bool) error { return nil }

// holdParent does nothing: Run refuses every run here, with errNoTree.
func (*group) holdParent(bool, []string, func(int)) {}

// heldParent is nil: no reaper is started here.
func (*group) heldParent() error { return nil }

// reaperLost is nil: no reaper is started here.
func (*group) reaperLost() error { return nil }
