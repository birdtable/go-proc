package proc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// TestPriorityLowStartsTheProgramAndItsChildBelowTheCaller: a run with PriorityLow gives its
// program, and the child the program starts, the priority below the caller's that the value says,
// read back by each from inside (getpriority, GetPriorityClass), with Terminal and without, and on
// macOS with Disclaim too; the same run with PriorityNormal gives both the caller's own. Where the
// system cannot lower a start alone, the run is refused with ErrNotHeld, and Holds says so first.
//
// What it costs when this fails: a background run the caller asked to yield, a build or an
// indexer, takes the machine at the caller's priority, or its children do, while the caller and
// the person at it wait; or a run the caller did not ask to lower is lowered.
func TestPriorityLowStartsTheProgramAndItsChildBelowTheCaller(t *testing.T) {
	t.Parallel()
	caller, err := ownPriority()
	if err != nil {
		t.Fatal(err)
	}
	if !lowHere {
		c := helperCmd(t, "priority")
		c.Priority = PriorityLow
		_, holds := Holds(c)
		res, err := Run(t.Context(), c)
		if !errors.Is(holds, ErrNotHeld) || !errors.Is(err, ErrNotHeld) || !errors.Is(err, ErrRefused) || res.Code != -1 {
			t.Fatalf("PriorityLow where nothing lowers a start alone: Holds %v, Run %v, Code %d; want both to wrap ErrNotHeld", holds, err, res.Code)
		}
		return
	}
	type run struct {
		p        Priority
		terminal bool
		disclaim bool
	}
	runs := []run{{PriorityNormal, false, false}, {PriorityLow, false, false}, {PriorityLow, true, false}}
	if disclaimHere && symbol(disclaimSymbol) != 0 {
		runs = append(runs, run{PriorityLow, false, true}, run{PriorityNormal, false, true})
	}
	for _, r := range runs {
		c := helperCmd(t, "priority")
		c.Priority, c.Terminal, c.Disclaim = r.p, r.terminal, r.disclaim
		if _, err := Holds(c); err != nil {
			t.Fatalf("Holds of %+v: %v", r, err)
		}
		res, err := Run(t.Context(), c)
		want := caller
		if r.p == PriorityLow {
			want = lowPriority(caller)
		}
		if line := fmt.Sprintf("self %d\nchild %d\n", want, want); err != nil || res.Code != 0 || string(res.Stdout) != line {
			t.Errorf("a run of %+v from a caller at %d: %v, Code %d, stdout %q, stderr %q; want %q", r, caller, err, res.Code, res.Stdout, res.Stderr, line)
		}
	}
}

// TestAPriorityThatIsNoneOfTheValuesIsRefused: a Priority below PriorityNormal or above PriorityLow
// is refused by Run and by Holds with an error that wraps ErrRefused and not ErrNotHeld, and Code
// -1, and the helper that would make a file makes none; the control, PriorityNormal, makes it.
//
// What it costs when this fails: a value a later go-proc gives a meaning, or a cast's mistake, runs
// at a priority the caller never named, here the caller's own.
func TestAPriorityThatIsNoneOfTheValuesIsRefused(t *testing.T) {
	t.Parallel()
	for _, p := range []Priority{PriorityNormal - 1, PriorityLow + 1, PriorityNormal} {
		file := filepath.Join(t.TempDir(), "made")
		c := helperCmd(t, "touch", file)
		c.Priority = p
		_, holds := Holds(c)
		res, err := Run(t.Context(), c)
		_, statErr := os.Stat(file)
		if p == PriorityNormal {
			if holds != nil || err != nil || res.Code != 0 || statErr != nil {
				t.Errorf("PriorityNormal: Holds %v, Run %v, Code %d, the file %v; want it run", holds, err, res.Code, statErr)
			}
			continue
		}
		if !errors.Is(holds, errPriority) || !errors.Is(err, errPriority) || !errors.Is(err, ErrRefused) || errors.Is(err, ErrNotHeld) || res.Code != -1 || !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("Priority %d: Holds %v, Run %v, Code %d, the file %v; want both refused with errPriority, not ErrNotHeld, and no file", p, holds, err, res.Code, statErr)
		}
	}
}

// TestALowStartThroughASetIDBinaryIsRefusedBeforeItStarts: lowSelfRefused, which Run and Holds
// read through priorityRefused where PriorityLow starts through this binary, refuses a process
// whose effective ids are not its real ones, or whose binary's file is set-user-id or set-group-id,
// with an error that wraps ErrNotHeld and ErrRefused, and one whose path is unknown with errLowSelf
// and the cause; a process with neither is not refused.
//
// What it costs when this fails: a set-user-id binary's PriorityLow run reaches the shim, which
// starts nothing and says why on the run's stderr, so Run returns the program's exit 127 and a nil
// error, and Holds says the run holds: the caller sees a program that failed, not a start this
// binary cannot make.
func TestALowStartThroughASetIDBinaryIsRefusedBeforeItStarts(t *testing.T) {
	t.Parallel()
	gone := errors.New("no path")
	for name, mode := range map[string]fs.FileMode{"set ids": 0o755, "a set-user-id file": 0o755 | fs.ModeSetuid, "a set-group-id file": 0o755 | fs.ModeSetgid} {
		if err := lowSelfRefused(nil, name == "set ids", mode); !errors.Is(err, ErrNotHeld) || !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v, want an error wrapping ErrNotHeld and ErrRefused", name, err)
		}
	}
	if err := lowSelfRefused(gone, false, 0); !errors.Is(err, errLowSelf) || !errors.Is(err, gone) {
		t.Errorf("no path: %v, want errLowSelf and the cause", err)
	}
	if err := lowSelfRefused(nil, false, 0o755|fs.ModeSticky); err != nil {
		t.Errorf("neither: %v, want none", err)
	}
}

// TestLowNiceIsTenBelowAndNeverPastNineteen: lowNice gives ten more than the caller's nice, and 19,
// the lowest a nice goes, where that would pass it.
//
// What it costs when this fails: a run from a caller at nice 10 or more asks setpriority for a nice
// past 19, which Linux and macOS clamp but which reads back other than asked, and so fails every
// such start; or a run is lowered by another step than the doc says.
func TestLowNiceIsTenBelowAndNeverPastNineteen(t *testing.T) {
	t.Parallel()
	for nice, want := range map[int]int{-20: -10, -1: 9, 0: 10, 5: 15, 9: 19, 10: 19, 19: 19} {
		if got := lowNice(nice); got != want {
			t.Errorf("lowNice(%d) = %d, want %d", nice, got, want)
		}
	}
}
