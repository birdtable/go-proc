//go:build darwin || linux || windows

package proc

import (
	"errors"
	"slices"
)

// cmdlinesBudget is the most a Cmdlines listing holds in all: each argument's bytes and a
// cmdlineHeader for it. Past it, the listing ends with ErrCmdlinesBudget, partial.
const cmdlinesBudget = 64 << 20

// cmdlineHeader is what Cmdlines counts for each argument it keeps besides its bytes: a string's
// header, 16 bytes on a 64-bit system.
const cmdlineHeader = 16

// errCmdlinesBudget is what listCmdlines returns for ErrCmdlinesBudget: the value it was given
// here, so a value stored in ErrCmdlinesBudget later, nil included, never makes a partial list
// read as whole.
var errCmdlinesBudget = ErrCmdlinesBudget

// listCmdlines is each of pids whose read gives arguments, read through g and kept in order of pid,
// held to cmdlinesBudget: where the next entry would take what the list holds past it, the list ends
// there, partial, the lowest pids alone, with ErrCmdlinesBudget. start begins the read of a pid, as
// readGate.argv says. A pid whose read gives none is left out; one g leaves unread is left out and
// named in a *CmdlinesUnreadError, joined with ErrCmdlinesBudget where the list also ends there.
func listCmdlines(g *readGate, pids []int, start func(pid int) func() ([]string, bool)) ([]Cmdline, error) {
	slices.Sort(pids)
	list := make([]Cmdline, 0, len(pids))
	var unread []int
	held := 0
	for _, pid := range pids {
		argv, state := g.argv(pid, start)
		switch state {
		case readKept:
		case readNone:
			continue
		case readLate:
			unread = append(unread, pid)
			continue
		}
		n := 0
		for _, a := range argv {
			n += len(a) + cmdlineHeader
		}
		if n > cmdlinesBudget-held {
			return list, unreadJoined(unread, errCmdlinesBudget)
		}
		held += n
		list = append(list, Cmdline{Pid: pid, Argv: argv})
	}
	return list, unreadJoined(unread, nil)
}

// unreadJoined is err, nil or ErrCmdlinesBudget, with a *CmdlinesUnreadError of unread joined to it
// where unread names a pid.
func unreadJoined(unread []int, err error) error {
	if len(unread) == 0 {
		return err
	}
	u := &CmdlinesUnreadError{Pids: unread}
	if err == nil {
		return u
	}
	return errors.Join(u, err)
}
