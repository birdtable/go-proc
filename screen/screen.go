// Package screen says whether the machine's screen is locked, and whether a key or the pointer was
// used within a time the caller names. It starts no program.
//
// Each answer is Yes, No or Unread, and an Unread one has an error that says why. Unread is never
// "not locked" or "no input": a caller that must not act on a guess treats it as neither.
//
// Both answers are about the session on the machine's own console, its screen and keyboard. On
// macOS they are the same whoever asks, so also over ssh. On Windows a session can ask only about
// itself, so a caller in another session than the console's, a service or a remote desktop among
// them, gets Unread for both. On every other system both are Unread, with an error that matches
// errors.ErrUnsupported.
//
// On macOS the answers rest on two properties of the I/O Registry, IOConsoleUsers and HIDIdleTime.
// Apple documents neither, so a later macOS may make both answers Unread. One that renames both of a
// session's lock keys, CGSSessionScreenIsLocked and CGSSessionScreenLockedTime, is not caught: a
// locked screen would then read No.
//
// Keys and clicks that a program sends may count as input. Microsoft says so of SendInput; for
// macOS nothing was found that says either way.
//
// The package keeps what it reads about a person to itself: it returns no account name, no id and
// no idle time, and none stands in an error.
package screen

import (
	"errors"
	"time"
)

// Answer is one answer of a Reading. Its zero value is Unread.
type Answer int

const (
	// Unread is no answer: the system did not say, and the Reading's error for it says why.
	Unread Answer = iota
	// No is that it is not so.
	No
	// Yes is that it is so.
	Yes
)

// Reading is what Read found, each answer by itself: one can be Unread while the other is not.
type Reading struct {
	// Locked is whether the console's screen is locked.
	Locked Answer
	// LockedErr is why Locked is Unread, and nil when it is not.
	LockedErr error
	// Input is whether a key or the pointer was used within the time Read was given.
	Input Answer
	// InputErr is why Input is Unread, and nil when it is not.
	InputErr error
}

// Read reads both answers now. Input is Yes when the last key or pointer input is within or less
// ago, and Unread when within is zero or less. How long ago it was is not returned, as that would
// tell when a person is at work.
//
// On macOS it isn't known whether the system notes each key and each move at once, so No for a
// within of a few seconds is less sure than for a minute. Windows counts the time in steps of 10 to
// 16 milliseconds. After 24.8 days without input Input is Unread there, and after 49.7 days the
// count starts again at 0.
func Read(within time.Duration) Reading {
	return read(within)
}

// errWithin is InputErr for a within no input can fall in.
var errWithin = errors.New("the time to look back over is zero or less")

// answer is Yes or No.
func answer(yes bool) Answer {
	if yes {
		return Yes
	}
	return No
}

// recent is Input's answer for a last input idle ago. Its error never says how long that is.
func recent(idle, within time.Duration) (Answer, error) {
	if within <= 0 {
		return Unread, errWithin
	}
	return answer(idle <= within), nil
}
