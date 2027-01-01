package service

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// macLabel is the label of the macOS plan of plans, in the login session of hostOf.
const macLabel = "gui/501/com.example.app"

// bootsOut is a call that boots the plan's label out on macOS, with the plist on disk before it.
type bootsOut struct {
	name string
	call func(context.Context, host, Plan, Runner) error
	disk string
}

// eachBootsOut is Install over another plist of the label, and Remove and Stop of the plan's own.
func eachBootsOut() []bootsOut {
	own := plist("com.example.app")
	return []bootsOut{
		{"Install", install, strings.Replace(own, "/usr/bin/true", "/usr/bin/false", 1)},
		{"Remove", remove, own},
		{"Stop", stop, own},
	}
}

// onMac is a macOS whose launchd holds labels, with disk as the plist at the plan's path, or none
// where it is empty, and whose wait after a bootout asks each millisecond for bound.
func onMac(t *testing.T, bound time.Duration, disk string, labels ...string) (host, Plan, *system) {
	t.Helper()
	dir := t.TempDir()
	h, p := hostOf("darwin", dir), plans(dir)["darwin"]
	h.waits = waits{pause: time.Millisecond, bound: bound}
	if disk != "" {
		if err := os.WriteFile(p.Files[0].Path, []byte(disk), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return h, p, &system{goos: "darwin", labels: labels}
}

// afterBootout is sys's runner, which gives the nth launchctl print after a bootout to answer, and
// counts in prints those prints and in loads each launchctl bootstrap.
func afterBootout(sys *system, nth int, prints, loads *int, answer Runner) Runner {
	booted := false
	return func(ctx context.Context, argv []string) ([]byte, int, error) {
		switch argv[1] {
		case "bootout":
			booted = true
		case "bootstrap":
			*loads++
		case "print":
			if !booted {
				break
			}
			if *prints++; *prints == nth {
				return answer(ctx, argv)
			}
		}
		return sys.run(ctx, argv)
	}
}

// TestEveryBootoutWaitsUntilLaunchdHoldsTheLabelNoMore: on a fake launchd that still shows a label by
// two prints after its bootout, Install of a changed plist, Stop, and Remove of the plan's plist, of
// one with another Label and of none, each succeed, and ask launchctl print of the label that was
// booted out until it exits 113 before the next step: Install's bootstrap, and Remove's bootout of
// the plan's name and its last question.
//
// What it costs when this fails: a program that takes a second to end makes the bootstrap after it be
// refused, so an upgrade leaves nothing running; a removal says it failed when it did not; or a Start
// right after a Stop meets the label on its way out.
func TestEveryBootoutWaitsUntilLaunchdHoldsTheLabelNoMore(t *testing.T) {
	t.Parallel()
	const stale = "gui/501/com.example.old"
	own := plist("com.example.app")
	asks := func(target string, n int) [][]string {
		return slices.Repeat([][]string{{"launchctl", "print", target}}, n)
	}
	list := [][]string{{"launchctl", "print-disabled", "gui/501"}}
	byName, byPath := [][]string{{"launchctl", "bootout", macLabel}}, [][]string{{"launchctl", "bootout", "gui/501", "<plist>"}}
	load := [][]string{{"launchctl", "bootstrap", "gui/501", "<plist>"}}
	rows := []struct {
		claim, disk string
		labels      []string
		call        func(context.Context, host, Plan, Runner) error
		want        [][]string
	}{
		{"Install of a changed plist", eachBootsOut()[0].disk, []string{"com.example.app"}, install, slices.Concat(list, asks(macLabel, 1), byName, asks(macLabel, 3), load, asks(macLabel, 1))},
		{"Stop", own, []string{"com.example.app"}, stop, slices.Concat(asks(macLabel, 1), byName, asks(macLabel, 3))},
		{"Remove", own, []string{"com.example.app"}, remove, slices.Concat(asks(macLabel, 1), byPath, asks(macLabel, 3), asks(macLabel, 1))},
		{"Remove of a plist with another Label", plist("com.example.old"), []string{"com.example.old", "com.example.app"}, remove, slices.Concat(asks(stale, 1), byPath, asks(stale, 3), asks(macLabel, 1), byName, asks(macLabel, 3), asks(macLabel, 1))},
		{"Remove with no plist on disk", "", []string{"com.example.app"}, remove, slices.Concat(asks(macLabel, 1), byName, asks(macLabel, 3), asks(macLabel, 1))},
	}
	for _, r := range rows {
		h, p, sys := onMac(t, time.Minute, r.disk, r.labels...)
		sys.slow = 2
		if err := r.call(t.Context(), h, p, sys.run); err != nil {
			t.Errorf("%s: %v", r.claim, err)
		}
		got := slices.Clone(sys.ran)
		for i := range got {
			got[i] = slices.Clone(got[i])
			for j := range got[i] {
				got[i][j] = strings.Replace(got[i][j], p.Files[0].Path, "<plist>", 1)
			}
		}
		if !slices.EqualFunc(got, r.want, slices.Equal) {
			t.Errorf("%s ran\n%q\nwant\n%q", r.claim, got, r.want)
		}
	}
	if len(rows) != 5 {
		t.Fatalf("%d rows", len(rows))
	}
}

// TestALabelStillHeldWhenTheWaitEndsIsErrStillHeld: Install of a changed plist, Remove and Stop of a
// label launchd goes on holding after its bootout each end at the wait's bound, and at the end of the
// caller's ctx, between two questions or while launchctl runs, with an error that matches
// ErrStillHeld, names the label and says that nothing new was loaded. It matches ctx's error where
// ctx ended the wait, and no ctx's error at the bound. No bootstrap is run, and the plist that was on
// disk is there; the same call again, once launchd holds the label no more, succeeds.
//
// What it costs when this fails: a program that never ends hangs the caller that upgrades it, or the
// caller cannot tell "still ending" from a refusal, or a second try finds the new plist on disk and
// takes it for the one launchd runs.
func TestALabelStillHeldWhenTheWaitEndsIsErrStillHeld(t *testing.T) {
	t.Parallel()
	ends := []struct {
		claim      string
		bound      time.Duration
		ctx, inRun bool // the caller's ctx ends the wait; it ends while launchctl print runs
	}{
		{"at the bound", 20 * time.Millisecond, false, false},
		{"at the bound, while launchctl runs", 20 * time.Millisecond, false, true},
		{"at ctx's end", time.Minute, true, false},
		{"at ctx's end, while launchctl runs", time.Minute, true, true},
	}
	checked := 0
	for _, e := range ends {
		for _, c := range eachBootsOut() {
			checked++
			claim := c.name + ", " + e.claim
			h, p, sys := onMac(t, e.bound, c.disk, "com.example.app")
			sys.slow = -1
			// Ten seconds end the rows of the bound too, were there none, by an error they refuse.
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			var prints, loads int
			err := c.call(ctx, h, p, afterBootout(sys, 2, &prints, &loads, func(within context.Context, argv []string) ([]byte, int, error) {
				if e.ctx {
					cancel()
				}
				if e.inRun {
					<-within.Done()
					return nil, 0, within.Err()
				}
				return sys.run(within, argv)
			}))
			cancel()
			if !errors.Is(err, ErrStillHeld) || !strings.Contains(err.Error(), macLabel) || !strings.Contains(err.Error(), "nothing new was loaded") {
				t.Errorf("%s: %v, want ErrStillHeld naming %s and saying that nothing new was loaded", claim, err, macLabel)
			}
			if errors.Is(err, context.Canceled) != e.ctx || errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s: %v, want an error that matches context.Canceled: %t, and never DeadlineExceeded", claim, err, e.ctx)
			}
			if b, rerr := os.ReadFile(p.Files[0].Path); rerr != nil || !bytes.Equal(b, []byte(c.disk)) || loads != 0 {
				t.Errorf("%s: the plist on disk is %q (%v) and %d bootstraps ran, want the plist that was there and none", claim, b, rerr, loads)
			}
			sys.slow, sys.going = 0, map[string]int{"com.example.app": 0} // the next print finds it gone
			if err := c.call(t.Context(), h, p, sys.run); err != nil {
				t.Errorf("%s: the call again, once the label is gone: %v", claim, err)
			}
		}
	}
	if checked != 12 {
		t.Fatalf("%d rows", checked)
	}
}

// TestAPrintThatCannotBeReadAfterABootoutIsNotErrStillHeld: Install of a changed plist, Remove and
// Stop whose first or second launchctl print after the bootout exits 1, or could not be run, each
// return that as an error of its own, which does not match ErrStillHeld; no more is asked, no
// bootstrap is run, and the plist that was on disk is there.
//
// What it costs when this fails: an answer nobody could read is taken for "gone", so a plist is
// bootstrapped over a label that may be held or a plist is deleted whose job still runs, or it is
// taken for "still held", and the caller waits for a program that ended long ago.
func TestAPrintThatCannotBeReadAfterABootoutIsNotErrStillHeld(t *testing.T) {
	t.Parallel()
	answers := []struct {
		says   string
		answer Runner
	}{
		{"exited 1: not permitted", func(context.Context, []string) ([]byte, int, error) { return []byte("not permitted"), 1, nil }},
		{"exec: not found", func(context.Context, []string) ([]byte, int, error) { return nil, 0, errors.New("exec: not found") }},
	}
	checked := 0
	for _, a := range answers {
		for _, nth := range []int{1, 2} {
			for _, c := range eachBootsOut() {
				checked++
				h, p, sys := onMac(t, time.Minute, c.disk, "com.example.app")
				sys.slow = -1
				var prints, loads int
				err := c.call(t.Context(), h, p, afterBootout(sys, nth, &prints, &loads, a.answer))
				if err == nil || errors.Is(err, ErrStillHeld) || !strings.Contains(err.Error(), a.says) {
					t.Errorf("%s, whose print %d after the bootout %s: %v, want that error and not ErrStillHeld", c.name, nth, a.says, err)
				}
				if b, rerr := os.ReadFile(p.Files[0].Path); rerr != nil || !bytes.Equal(b, []byte(c.disk)) || prints != nth || loads != 0 {
					t.Errorf("%s, whose print %d after the bootout %s: the plist on disk is %q (%v), %d prints and %d bootstraps ran; want the plist that was there, %d and none", c.name, nth, a.says, b, rerr, prints, loads, nth)
				}
			}
		}
	}
	if checked != 12 {
		t.Fatalf("%d rows", checked)
	}
}

// TestABootstrapRefusedOnceTheLabelIsGoneSaysWhatLaunchdHeld: an Install whose bootstrap exits 5,
// after the bootout of a changed plist's label or where launchd held none, returns launchctl's exit
// and text and says that launchd held no such label when it was asked just before; it does not match
// ErrStillHeld, and the bootstrap of that plist is run once. After the bootout the old plist's is run
// once too, which is refused as well. launchd is asked once more in between, as it may hold the label.
//
// What it costs when this fails: exit 5, which launchctl gives for several causes, is read as "still
// ending", so a caller tries again for ever what launchd refuses for good, or a person is not told
// that the label was gone.
func TestABootstrapRefusedOnceTheLabelIsGoneSaysWhatLaunchdHeld(t *testing.T) {
	t.Parallel()
	for claim, labels := range map[string][]string{"after a bootout": {"com.example.app"}, "with no label held": nil} {
		h, p, sys := onMac(t, time.Minute, eachBootsOut()[0].disk, labels...)
		sys.fail = map[string]int{"bootstrap": 5}
		var prints, loads int
		err := install(t.Context(), h, p, afterBootout(sys, 0, &prints, &loads, nil))
		if err == nil || errors.Is(err, ErrStillHeld) || !strings.Contains(err.Error(), "exited 5: refused") || !strings.Contains(err.Error(), "launchd held no "+macLabel) {
			t.Errorf("%s: %v, want launchctl's exit and text, that launchd held no %s, and not ErrStillHeld", claim, err, macLabel)
		}
		if loads != 1+len(labels) || prints != 2*len(labels) {
			t.Errorf("%s: %d bootstraps and %d prints after a bootout ran, want %d and %d", claim, loads, prints, 1+len(labels), 2*len(labels))
		}
	}
}
