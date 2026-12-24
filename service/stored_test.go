package service

import (
	"errors"
	"testing"
)

// storeNil stores nil in *v, as any package of the binary can store it in an exported var, until t
// ends, and gives the value *v held.
func storeNil(t *testing.T, v *error) error {
	t.Helper()
	was := *v
	*v = nil
	t.Cleanup(func() { *v = was })
	return was
}

// TestANilStoredInTheExportedRefusalsRefusesStill: with nil stored in ErrAbsent, ErrNoLogin,
// ErrNotRunning, ErrOnDisabledList, ErrPercent, ErrStillHeld and ErrUsage, a system with no tool, a
// plan with nothing to start it at login, a manager that does not run, a label on launchd's disabled
// list, a task whose command holds a %, a label still held after its bootout, and a unit name a tool
// would misread are still refused, each with the value its exported name was built with, ErrAbsent's
// with errors.ErrUnsupported too. Once each holds its value
// again, errors.Is matches each refusal by it.
//
// What it costs when this fails: `service.ErrAbsent = nil` anywhere in the binary gives a system
// with no tool an empty tool and no error, a nil ErrPercent lets a task through whose % Task
// Scheduler reads as a variable, and a nil ErrNotRunning makes Check's no an answer that could not be
// read.
func TestANilStoredInTheExportedRefusalsRefusesStill(t *testing.T) {
	// serial: stores nil in ErrAbsent, ErrNoLogin, ErrNotRunning, ErrOnDisabledList, ErrPercent, ErrStillHeld and ErrUsage, which the package's other tests read
	absent, noLogin, percent, use := storeNil(t, &ErrAbsent), storeNil(t, &ErrNoLogin), storeNil(t, &ErrPercent), storeNil(t, &ErrUsage)
	listed, down, held := storeNil(t, &ErrOnDisabledList), storeNil(t, &ErrNotRunning), storeNil(t, &ErrStillHeld)
	still := stillHeld(t.Context(), tool{session: "gui/501"}, "com.example.app")
	_, folders := foldersOf("plan9", 0)
	_, tool := toolOf(host{goos: "plan9"}, Plan{}, nil, true)
	stopped := managerRuns(t.Context(), host{goos: "linux", booted: func() (bool, error) { return false, nil }}, System, new(system).run)
	rows := []struct {
		what string
		err  error
		want *error
		was  error
	}{
		{"the folders on a system with no tool", folders, &ErrAbsent, absent},
		{"the tool on a system with no tool", tool, &ErrAbsent, absent},
		{"a task whose command holds a %", percentFree(`<Task><Actions><Exec><Command>C:\a%PATH%</Command></Exec></Actions></Task>`), &ErrPercent, percent},
		{"a unit name that starts with -", checkName("-x"), &ErrUsage, use},
		{"a plan with nothing to start it at login", refuseLogin("no trigger"), &ErrNoLogin, noLogin},
		{"a plan with nothing to start it at login, as a misuse", refuseLogin("no trigger"), &ErrUsage, use},
		{"a label on launchd's disabled list", onList{"listed"}, &ErrOnDisabledList, listed},
		{"a manager that does not run", stopped, &ErrNotRunning, down},
		{"a label still held after its bootout", still, &ErrStillHeld, held},
	}
	for _, r := range rows {
		if !errors.Is(r.err, r.was) {
			t.Errorf("%s, with nil stored: %v, want the refusal as built", r.what, r.err)
		}
	}
	for _, err := range []error{folders, tool} {
		if !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%v, with nil in ErrAbsent, does not match errors.ErrUnsupported", err)
		}
	}
	ErrAbsent, ErrNoLogin, ErrNotRunning, ErrOnDisabledList, ErrPercent, ErrStillHeld, ErrUsage = absent, noLogin, down, listed, percent, held, use
	for _, r := range rows {
		if !errors.Is(r.err, *r.want) {
			t.Errorf("%s: %v does not match its exported name once it holds its value again", r.what, r.err)
		}
	}
}
