//go:build darwin || linux || windows

package proc

import "slices"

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

// listCmdlines is each of pids whose arguments read gives, read and kept in order of pid, held to
// cmdlinesBudget: where the next entry would take what the list holds past it, the list ends
// there, partial, the lowest pids alone, with ErrCmdlinesBudget. A pid read refuses is left out.
func listCmdlines(pids []int, read func(pid int) ([]string, bool)) ([]Cmdline, error) {
	slices.Sort(pids)
	list := make([]Cmdline, 0, len(pids))
	held := 0
	for _, pid := range pids {
		argv, ok := read(pid)
		if !ok {
			continue
		}
		n := 0
		for _, a := range argv {
			n += len(a) + cmdlineHeader
		}
		if n > cmdlinesBudget-held {
			return list, errCmdlinesBudget
		}
		held += n
		list = append(list, Cmdline{Pid: pid, Argv: argv})
	}
	return list, nil
}
