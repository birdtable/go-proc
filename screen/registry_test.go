package screen

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// yes and no are a registry's two booleans.
var (
	yes = value{kind: boolean, yes: true} //nolint:gochecknoglobals // a value no test writes, which Go has no constant for
	no  = value{kind: boolean}            //nolint:gochecknoglobals // as yes
)

// atConsole is a session on the console with its login done, and locked as its lock key.
func atConsole(locked value) session {
	return session{onConsole: yes, loginDone: yes, locked: locked}
}

// unlocked is a registry both of whose answers are read, No for the lock, with a last input 30 s ago.
func unlocked() registry {
	return registry{
		sessions: []session{atConsole(no)},
		flag:     no,
		idle:     value{kind: number, n: int64(30 * time.Second)},
	}
}

// check wants r's answers over a minute to be locked and input, each with an error exactly where it
// is Unread. It prints the answers and never the reading's errors, which the test over them holds.
func check(t *testing.T, name string, got Reading, locked, input Answer) {
	t.Helper()
	if got.Locked != locked || (got.LockedErr != nil) != (locked == Unread) {
		t.Errorf("%s: Locked is %d, with a reason %t; want %d, and a reason only for Unread (0)", name, got.Locked, got.LockedErr != nil, locked)
	}
	if got.Input != input || (got.InputErr != nil) != (input == Unread) {
		t.Errorf("%s: Input is %d, with a reason %t; want %d, and a reason only for Unread (0)", name, got.Input, got.InputErr != nil, input)
	}
}

// TestOnMacOSTheLockIsTheConsoleSessionsKey: with one session on the console, its login done, Locked
// is Yes for a CGSSessionScreenIsLocked of true, whatever IOConsoleLocked says, and No for one of
// false. A key that is no boolean is Unread, and a session that is not on the console counts for
// nothing, locked or not. Input is read all the same.
//
// What it costs when this fails: an agent takes the keyboard from a person behind a locked screen,
// or an unread lock is given as "not locked".
func TestOnMacOSTheLockIsTheConsoleSessionsKey(t *testing.T) {
	t.Parallel()
	away := session{onConsole: no, loginDone: yes, locked: yes}
	for _, tc := range []struct {
		name     string
		sessions []session
		flag     value
		want     Answer
	}{
		{"locked", []session{atConsole(yes)}, yes, Yes},
		{"locked, with the flag not there yet", []session{atConsole(yes)}, no, Yes},
		{"unlocked", []session{atConsole(no)}, no, No},
		{"unlocked, beside a locked session off the console", []session{away, atConsole(no)}, no, No},
		{"locked, beside a session with no console key", []session{{}, atConsole(yes)}, yes, Yes},
		{"a number for the key", []session{atConsole(value{kind: number, n: 1})}, no, Unread},
		{"a string for the key", []session{atConsole(value{kind: otherKind})}, no, Unread},
	} {
		r := unlocked()
		r.sessions, r.flag = tc.sessions, tc.flag
		check(t, tc.name, r.reading(time.Minute), tc.want, Yes)
	}
}

// TestOnMacOSAnAbsentLockKeyIsNoOnlyWhereTheFlagIsFalse: a console session with no
// CGSSessionScreenIsLocked is No where IOConsoleLocked is false, and Unread where that is true,
// missing or no boolean.
//
// What it costs when this fails: a macOS that renames the key makes every locked screen "not
// locked", or one that leaves the key out while unlocked never answers No.
func TestOnMacOSAnAbsentLockKeyIsNoOnlyWhereTheFlagIsFalse(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		flag value
		want Answer
	}{
		{"the flag false", no, No},
		{"the flag true", yes, Unread},
		{"no flag", value{}, Unread},
		{"a number for the flag", value{kind: number}, Unread},
		{"a string for the flag", value{kind: otherKind}, Unread},
	} {
		r := unlocked()
		r.sessions, r.flag = []session{atConsole(value{})}, tc.flag
		check(t, tc.name, r.reading(time.Minute), tc.want, Yes)
	}
}

// TestOnMacOSNoOneSessionOnTheConsoleLeavesBothUnread: with no session, none on the console, two on
// it, one whose login is not done, a console or login key that is no boolean, or sessions that were
// not read, both answers are Unread, though IOConsoleLocked is false and HIDIdleTime is there.
//
// What it costs when this fails: with nobody logged in, the answers are "not locked" and "no input",
// and a caller takes the login window for an unattended desktop.
func TestOnMacOSNoOneSessionOnTheConsoleLeavesBothUnread(t *testing.T) {
	t.Parallel()
	other := value{kind: otherKind}
	for _, tc := range []struct {
		name     string
		sessions []session
		err      error
	}{
		{"no session", nil, nil},
		{"none on the console", []session{{onConsole: no, loginDone: yes, locked: no}}, nil},
		{"no console key", []session{{loginDone: yes, locked: no}}, nil},
		{"two on the console", []session{atConsole(no), atConsole(no)}, nil},
		{"the login not done", []session{{onConsole: yes, loginDone: no, locked: no}}, nil},
		{"no login key", []session{{onConsole: yes, locked: no}}, nil},
		{"a string for the console key", []session{{onConsole: other, loginDone: yes, locked: no}, atConsole(no)}, nil},
		{"a string for the login key", []session{{onConsole: yes, loginDone: other, locked: no}}, nil},
		{"sessions not read", []session{atConsole(no)}, errors.New("planted")},
	} {
		r := unlocked()
		r.sessions, r.sessionsErr = tc.sessions, tc.err
		check(t, tc.name, r.reading(time.Minute), Unread, Unread)
	}
}

// TestOnMacOSInputIsHIDIdleTimeWithinTheTime: Input is Yes for a HIDIdleTime at or under within, a
// nanosecond at least, and No a nanosecond over it. A HIDIdleTime of zero or less, missing, no
// number or not read, is Unread, and so is every within of zero or less. Locked is read all the same.
//
// What it costs when this fails: a caller is told "no input" while a person types, or "input" for
// ever by the 0 the system gives while its event system is not open.
func TestOnMacOSInputIsHIDIdleTimeWithinTheTime(t *testing.T) {
	t.Parallel()
	const within = time.Minute
	idle := func(n time.Duration) value { return value{kind: number, n: int64(n)} }
	for _, tc := range []struct {
		name   string
		idle   value
		err    error
		within time.Duration
		want   Answer
	}{
		{"the time exactly", idle(within), nil, within, Yes},
		{"a nanosecond over it", idle(within + 1), nil, within, No},
		{"a nanosecond", idle(1), nil, within, Yes},
		{"zero", idle(0), nil, within, Unread},
		{"less than zero", idle(-1), nil, within, Unread},
		{"missing", value{}, nil, within, Unread},
		{"a boolean", yes, nil, within, Unread},
		{"data", value{kind: otherKind}, nil, within, Unread},
		{"not read", idle(1), errors.New("planted"), within, Unread},
		{"a time of zero", idle(1), nil, 0, Unread},
		{"a time under zero", idle(1), nil, -time.Second, Unread},
	} {
		r := unlocked()
		r.idle, r.idleErr = tc.idle, tc.err
		check(t, tc.name, r.reading(tc.within), No, tc.want)
	}
}

// TestNoReasonGivesAnIdleTimeOrAnID: no reason for an Unread answer, macOS's or Windows', has a
// digit of the idle time, the tick counts or the session ids it was made from.
//
// What it costs when this fails: a caller's log tells when a person was last at the keyboard.
func TestNoReasonGivesAnIdleTimeOrAnID(t *testing.T) {
	t.Parallel()
	const planted = 987654321
	idle := unlocked()
	idle.idle.n = -planted
	busy := unlocked()
	busy.idle.n = planted
	for name, got := range map[string]Reading{
		"an idle time under zero":     idle.reading(time.Minute),
		"a time of zero":              busy.reading(0),
		"a last input ahead of now":   desktop{own: 1, console: 1, flags: flagUnlocked, last: planted, now: planted - 1}.reading(time.Minute),
		"flags windows does not know": desktop{own: 1, console: 1, flags: planted, last: 1, now: 2}.reading(time.Minute),
		"another session":             desktop{own: planted, console: planted - 1}.reading(time.Minute),
	} {
		found := false
		for _, err := range []error{got.LockedErr, got.InputErr} {
			if err == nil {
				continue
			}
			found = true
			if text := err.Error(); strings.Contains(text, "98765432") {
				t.Errorf("%s: the reason gives the figure it was made from: %q", name, text)
			}
		}
		if !found {
			t.Errorf("%s: no answer is Unread, so no reason was read", name)
		}
	}
}
