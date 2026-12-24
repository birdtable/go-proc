package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// ErrStillHeld is Install, Remove or Stop on macOS of a label launchd was told to boot out and still
// held when the wait for it to go ended, at the end of the caller's ctx, whose error it then matches
// too, or after 8 seconds. Nothing new was loaded: Install puts back the plist that was on disk, and
// Remove keeps it. launchd goes on ending the program, so the same call can be made again once
// launchctl print exits 113 for the label. A launchctl print that could not be read does not match it,
// except one that fails as the wait ends, after an earlier one said that the label was held.
var ErrStillHeld = errors.New("launchd still holds the label it was told to boot out")

// errStillHeld is ErrStillHeld as built, which the package's own errors wrap, so a program that
// stores another value in the exported name changes no answer.
var errStillHeld = ErrStillHeld

// bootoutPause is the time between two questions whether launchd still holds a label it was told to
// boot out, and bootoutBound the time after which no more is asked. launchd ends a program by
// SIGTERM, and by SIGKILL once the job's ExitTimeOut is over. launchd.plist(5) gives that time no
// number where the plist sets none ("system-defined"); launchctl print says "exit timeout = 5", in
// seconds, for a job of the login session and for one of the system domain alike, read on macOS
// 27.2.1. The bound is that and 3 seconds for launchd to let the label go. A plist that sets a longer
// ExitTimeOut can outlast it, which is then ErrStillHeld.
const (
	bootoutPause = 100 * time.Millisecond
	bootoutBound = 8 * time.Second
)

// waits is how the wait after a bootout asks: with pause between two questions, for bound in all.
type waits struct{ pause, bound time.Duration }

// bootoutWaits is bootoutPause and bootoutBound, or under testing.Testing() alone what a test of the
// package planted in the host.
func (h host) bootoutWaits() waits {
	if testing.Testing() && h.waits != (waits{}) {
		return h.waits
	}
	return waits{pause: bootoutPause, bound: bootoutBound}
}

// holds is whether launchd holds label in the plan's domain, by launchctl print's exit.
func holds(ctx context.Context, t tool, label string, run Runner) (bool, error) {
	st, err := ask(ctx, "darwin", tool{query: []string{launchctl, "print", t.session + "/" + label}}, run)
	return st.Installed, err
}

// bootout runs argv, which boots label out, and waits until launchd holds it no more. launchctl can
// answer before the program has ended, and until it has, launchd takes no plist of the label.
func bootout(ctx context.Context, t tool, label string, argv []string, run Runner) error {
	if err := must(ctx, run, argv); err != nil {
		return err
	}
	within, cancel := context.WithTimeout(ctx, t.waits.bound)
	defer cancel()
	for read := false; ; read = true {
		held, err := holds(within, t, label, run)
		switch {
		case err != nil && read && within.Err() != nil:
			return stillHeld(ctx, t, label) // the wait ended while launchctl ran, and it was held before
		case err != nil:
			return fmt.Errorf("%s was booted out, and whether launchd still holds it could not be read: %w", label, err)
		case !held:
			return nil
		}
		select {
		case <-within.Done():
			return stillHeld(ctx, t, label)
		case <-time.After(t.waits.pause):
		}
	}
}

// stillHeld is the error of a wait that ended with label held: at ctx's end, whose error it matches
// too, or at the wait's own bound.
func stillHeld(ctx context.Context, t tool, label string) error {
	target := t.session + "/" + label
	then := "nothing new was loaded, and launchd goes on ending its program: make the call again once launchctl print " + target + " exits 113"
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %s, when the caller's context ended (%w); %s", errStillHeld, target, err, then)
	}
	return fmt.Errorf("%w: %s, %s after the bootout; %s", errStillHeld, target, t.waits.bound, then)
}
