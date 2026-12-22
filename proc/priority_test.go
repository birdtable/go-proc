package proc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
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
	for _, p := range []Priority{PriorityNormal - 1, PriorityReset, PriorityReset + 1, PriorityNormal} {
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

// TestAResetTreeStartsAtTheSystemsOrdinaryPriorityOrNotAtAll: a caller at the
// lowest priority there is, which it set on itself, starts a detached tree. It is set, not a
// PriorityLow run's: that one is ten below its own caller's nice, so the ordinary one where that
// caller's nice is -10, as a CI runner's may be. With Detached.Priority PriorityReset, on
// Windows the leader and the process it starts both read NORMAL_PRIORITY_CLASS, and on Unix, whose
// caller cannot lower its own nice, nothing starts and the error wraps ErrRefused and ErrNotHeld.
// With PriorityNormal both read the caller's lowest priority. From a caller at the ordinary
// priority, PriorityReset gives both that one on every system.
//
// What it costs when this fails: a background worker that starts the work itself leaves that work,
// and every build and test below it, behind everything else on the machine, or believes it did not.
func TestAResetTreeStartsAtTheSystemsOrdinaryPriorityOrNotAtAll(t *testing.T) {
	t.Parallel()
	caller, err := ownPriority()
	if err != nil {
		t.Fatal(err)
	}
	if unnamed(treeIDHere) != nil || !lowHere {
		if _, err := Start(Detached{Path: "./x", Priority: PriorityReset}); !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("a PriorityReset start where no tree starts: %v, want errors.ErrUnsupported", err)
		}
		return
	}
	both := func(p int) string { return fmt.Sprintf("self %d\nchild %d\n", p, p) }
	fromLow, fromOwn := "refused\n", "refused\n"
	if resetRaises {
		fromLow = both(ordinaryPriority)
	}
	if resetRaises || caller == ordinaryPriority {
		fromOwn = both(ordinaryPriority)
	}
	for _, r := range []struct {
		name string
		from int
		tree Priority
		want string
	}{
		{"PriorityReset from the lowest priority", lowestPriority, PriorityReset, fromLow},
		{"PriorityNormal from the lowest priority", lowestPriority, PriorityNormal, both(lowestPriority)},
		{"PriorityReset from the test's own priority", caller, PriorityReset, fromOwn},
	} {
		res, err := Run(t.Context(), helperCmd(t, "priority-tree", strconv.Itoa(int(r.tree)), strconv.Itoa(r.from)))
		if err != nil || res.Code != 0 || string(res.Stdout) != r.want {
			t.Errorf("%s: %v, Code %d, stdout %q, stderr %q; want %q", r.name, err, res.Code, res.Stdout, res.Stderr, r.want)
		}
	}
}

// TestADetachedPriorityOtherThanNormalAndResetIsRefused: Start with a Priority below
// PriorityNormal, PriorityLow, or above PriorityReset is refused with an error that wraps ErrRefused
// and not ErrNotHeld, gives no tree, and the helper that would make a file makes none.
//
// What it costs when this fails: a caller that asks for a low tree, which Start does not make, gets
// one at its own priority and is not told.
func TestADetachedPriorityOtherThanNormalAndResetIsRefused(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []Priority{PriorityNormal - 1, PriorityLow, PriorityReset + 1} {
		file := filepath.Join(t.TempDir(), "made")
		tree, err := Start(Detached{Path: exe, Args: []string{helperMode + "touch", file}, Priority: p})
		if tree.Leader != nil {
			_, _ = tree.Leader.Wait() // ended before the file is looked for; the row fails below
		}
		want := errDetachedPriority
		if no := unnamed(treeIDHere); no != nil {
			want = no
		}
		if _, statErr := os.Stat(file); !errors.Is(err, want) || errors.Is(err, ErrNotHeld) || tree != (Tree{}) || !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("Detached.Priority %d: %+v, %v, the file %v; want no tree, %v and no file", p, tree, err, statErr, want)
		}
	}
}

// TestAResetFromANiceOtherThanZeroIsRefused: resetFrom, which a PriorityReset start on Unix reads
// the caller's nice by, refuses every nice but 0, a raised one too, and a nice it could not read, with
// an error that wraps ErrRefused, ErrNotHeld and the read's own.
//
// What it costs when this fails: a tree the caller asked to start at the ordinary nice starts at
// another, and the caller is told it holds.
func TestAResetFromANiceOtherThanZeroIsRefused(t *testing.T) {
	t.Parallel()
	failed := errors.New("no nice")
	if err := resetFrom(0, nil); err != nil {
		t.Errorf("nice 0: %v, want none", err)
	}
	for _, nice := range []int{-20, -1, 1, 19} {
		if err := resetFrom(nice, nil); !errors.Is(err, ErrRefused) || !errors.Is(err, ErrNotHeld) {
			t.Errorf("nice %d: %v, want ErrRefused and ErrNotHeld", nice, err)
		}
	}
	if err := resetFrom(0, failed); !errors.Is(err, ErrRefused) || !errors.Is(err, ErrNotHeld) || !errors.Is(err, failed) {
		t.Errorf("a nice that could not be read: %v, want ErrRefused, ErrNotHeld and the read's error", err)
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
