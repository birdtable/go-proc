package screen

import (
	"errors"
	"math"
	"testing"
	"time"
)

// present is a desktop both of whose answers are read, No for the lock, with a last input 30 s ago.
func present() desktop {
	return desktop{own: 2, console: 2, flags: flagUnlocked, last: 1_000_000, now: 1_030_000}
}

// TestOnWindowsTheLockIsTheSessionsFlags: Locked is Yes for SessionFlags of 0, No for 1, and Unread
// for WTS_SESSIONSTATE_UNKNOWN, any other value and flags not read. Input is read all the same.
//
// What it costs when this fails: the two are the wrong way round, as Windows 7 gave them, or an
// unknown state is given as "not locked".
func TestOnWindowsTheLockIsTheSessionsFlags(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		flags int32
		err   error
		want  Answer
	}{
		{"locked", 0, nil, Yes},
		{"unlocked", 1, nil, No},
		{"unknown", -1, nil, Unread},
		{"a value of no name", 2, nil, Unread},
		{"not read", 1, errors.New("planted"), Unread},
	} {
		d := present()
		d.flags, d.flagsErr = tc.flags, tc.err
		check(t, tc.name, d.reading(time.Minute), tc.want, Yes)
	}
}

// TestOnWindowsACallerOffTheConsoleGetsBothUnread: a caller in another session than the console's,
// one while no session is on the console, and one whose own session was not read get Unread for both.
//
// What it costs when this fails: a service or a remote desktop session is told "no input" of a
// machine a person is typing at, as GetLastInputInfo answers for the caller's own session alone.
func TestOnWindowsACallerOffTheConsoleGetsBothUnread(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		own, console uint32
		err          error
	}{
		{"a service's session", 0, 2, nil},
		{"no session on the console", noConsole, noConsole, nil},
		{"its own session not read", 2, 2, errors.New("planted")},
	} {
		d := present()
		d.own, d.console, d.sessionErr = tc.own, tc.console, tc.err
		check(t, tc.name, d.reading(time.Minute), Unread, Unread)
	}
}

// TestOnWindowsInputIsTheTickCountWithinTheTime: Input is Yes for a last input at or under within
// before now, this same tick among them, and No a millisecond over it, also where the tick count
// wrapped between the two. A last input ahead of now, no input noted yet, one not read, and a within
// of zero or less, are Unread. Locked is read all the same.
//
// What it costs when this fails: a last input SendInput stamped ahead of now reads as 49 days ago,
// and the caller is told "no input" while keys are pressed.
func TestOnWindowsInputIsTheTickCountWithinTheTime(t *testing.T) {
	t.Parallel()
	const within = time.Minute
	for _, tc := range []struct {
		name      string
		last, now uint32
		err       error
		within    time.Duration
		want      Answer
	}{
		{"the time exactly", 1000, 61_000, nil, within, Yes},
		{"a millisecond over it", 1000, 61_001, nil, within, No},
		{"this tick", 1000, 1000, nil, within, Yes},
		{"over the wrap", math.MaxUint32 - 999, 1000, nil, within, Yes},
		{"over the wrap, too long ago", math.MaxUint32 - 999, 60_001, nil, within, No},
		{"ahead of now", 1001, 1000, nil, within, Unread},
		{"none noted yet", 0, 1000, nil, within, Unread},
		{"not read", 1000, 1000, errors.New("planted"), within, Unread},
		{"a time of zero", 1000, 1000, nil, 0, Unread},
		{"a time under zero", 1000, 1000, nil, -time.Second, Unread},
	} {
		d := present()
		d.last, d.now, d.lastErr = tc.last, tc.now, tc.err
		check(t, tc.name, d.reading(tc.within), No, tc.want)
	}
}
