package gitenv

import "strings"

// Names is names, for the tests of package gitenv_test, which hold git's own list to it. It is in a
// test file, so no build but a test's has it.
func Names() []string { return names() }

// ErrNoFolder, ErrRelative and ErrUnclean are the refusals of Home and NoHome, for the tests of
// package gitenv_test, which tell each refusal from the others.
var (
	ErrNoFolder = errNoFolder
	ErrRelative = errRelative
	ErrUnclean  = errUnclean
)

// The errors CommitMode refuses with, for the rows that match each refusal.
var (
	ErrNotRegular = errNotRegular
	ErrHeadMode   = errHeadMode
)

// HookEvents is each event ReadArgs pins off, read back from its hook.<event>.enabled=false
// arguments, for the tests that hold the pins to git's own table.
func HookEvents() []string {
	var events []string
	for _, a := range ReadArgs("") {
		if e, ok := strings.CutPrefix(a, "hook."); ok {
			if e, ok = strings.CutSuffix(e, ".enabled=false"); ok {
				events = append(events, e)
			}
		}
	}
	return events
}
