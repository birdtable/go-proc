package screen

import (
	"errors"
	"time"
)

// kind is what a registry property's value is, as far as an answer needs it.
type kind int

const (
	absent    kind = iota // no such property or key
	boolean               // a CFBoolean
	number                // a CFNumber that fits an int64
	otherKind             // anything else
)

// value is one registry value: yes is a boolean's, n a number's. The reader makes one only of the
// keys named here, never of a session's account name or ids.
type value struct {
	kind kind
	yes  bool
	n    int64
}

// flag is a boolean's value, with an absent one false, as Apple's kernel reads a session's keys. ok
// is false for a value of another kind.
func (v value) flag() (yes, ok bool) {
	return v.kind == boolean && v.yes, v.kind == boolean || v.kind == absent
}

// session is the three keys read of one entry of IOConsoleUsers.
type session struct {
	onConsole value // kCGSSessionOnConsoleKey
	loginDone value // kCGSessionLoginDoneKey
	locked    value // CGSSessionScreenIsLocked
}

// registry is what macOS's I/O Registry gives for the two answers.
type registry struct {
	sessions    []session // IOConsoleUsers, a property of the registry's root
	sessionsErr error     // why sessions was not read
	flag        value     // IOConsoleLocked, a property of the same root
	idle        value     // HIDIdleTime, in nanoseconds, a property of IOHIDSystem
	idleErr     error     // why idle was not read
}

// The reasons an answer is Unread on macOS. Each names a key, and none a value read.
var (
	errNoSession     = errors.New("no session is on the console")
	errManySessions  = errors.New("more than one session is said to be on the console")
	errNoLogin       = errors.New("nobody is logged in at the console")
	errSessionKind   = errors.New("IOConsoleUsers has an entry whose console or login key is no boolean")
	errLockedKind    = errors.New("CGSSessionScreenIsLocked is no boolean")
	errFlagUnread    = errors.New("the console's session has no CGSSessionScreenIsLocked, and IOConsoleLocked is missing or no boolean")
	errFlagDisagrees = errors.New("the console's session has no CGSSessionScreenIsLocked, but IOConsoleLocked is true")
	errIdleAbsent    = errors.New("IOHIDSystem has no HIDIdleTime")
	errIdleKind      = errors.New("HIDIdleTime is no number")
	errIdleZero      = errors.New("HIDIdleTime is zero or less, as when the event system is not open")
)

// reading is the two answers of r. With no session on the console to answer for, both are Unread.
func (r registry) reading(within time.Duration) Reading {
	s, err := r.console()
	if err != nil {
		return Reading{LockedErr: err, InputErr: err}
	}
	var out Reading
	out.Locked, out.LockedErr = r.locked(s)
	out.Input, out.InputErr = r.input(within)
	return out
}

// console is the one session that is on the console with its login done.
func (r registry) console() (session, error) {
	if r.sessionsErr != nil {
		return session{}, r.sessionsErr
	}
	var on []session
	for _, s := range r.sessions {
		yes, ok := s.onConsole.flag()
		if !ok {
			return session{}, errSessionKind
		}
		if yes {
			on = append(on, s)
		}
	}
	switch len(on) {
	case 0:
		return session{}, errNoSession
	case 1:
	default:
		return session{}, errManySessions
	}
	done, ok := on[0].loginDone.flag()
	if !ok {
		return session{}, errSessionKind
	}
	if !done {
		return session{}, errNoLogin
	}
	return on[0], nil
}

// locked is whether s, the console's session, is locked. With no key for it s is not locked, as
// Apple's kernel reads it, but only where IOConsoleLocked reads false too: a macOS that renamed the
// key would otherwise make every locked screen a No. IOConsoleLocked is no answer by itself, as it
// is also true with nobody logged in.
func (r registry) locked(s session) (Answer, error) {
	switch s.locked.kind {
	case boolean:
		return answer(s.locked.yes), nil
	case absent:
	default:
		return Unread, errLockedKind
	}
	switch {
	case r.flag.kind != boolean:
		return Unread, errFlagUnread
	case r.flag.yes:
		return Unread, errFlagDisagrees
	}
	return No, nil
}

// input is whether HIDIdleTime is within or less.
func (r registry) input(within time.Duration) (Answer, error) {
	switch {
	case r.idleErr != nil:
		return Unread, r.idleErr
	case r.idle.kind == absent:
		return Unread, errIdleAbsent
	case r.idle.kind != number:
		return Unread, errIdleKind
	case r.idle.n <= 0:
		return Unread, errIdleZero
	}
	return recent(time.Duration(r.idle.n), within)
}
