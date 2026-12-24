package screen

import (
	"errors"
	"math"
	"time"
)

// noConsole is WTSGetActiveConsoleSessionId's answer while no session is attached to the console.
const noConsole = 0xFFFFFFFF

// WTSINFOEX_LEVEL1_W's SessionFlags. The third, WTS_SESSIONSTATE_UNKNOWN, is any other value here.
// Windows 7 gives the two the other way round; Go runs on none so old.
const (
	flagLocked   = 0
	flagUnlocked = 1
)

// desktop is what Windows gives for the two answers.
type desktop struct {
	own        uint32 // the caller's session
	console    uint32 // the session on the console, or noConsole
	sessionErr error  // why own was not read
	flags      int32  // the session's SessionFlags
	flagsErr   error  // why flags was not read
	last       uint32 // GetLastInputInfo's dwTime, the tick count at the last input
	now        uint32 // the tick count, read after last
	lastErr    error  // why last was not read
}

// The reasons an answer is Unread on Windows. None names a session's id.
var (
	errDetached     = errors.New("no session is on the console")
	errOtherSession = errors.New("the caller's session is not the one on the console")
	errFlagsUnknown = errors.New("windows does not say whether the session is locked")
	errNoInputYet   = errors.New("windows has noted no input in this session")
	errInputAhead   = errors.New("the last input's tick count is ahead of now, or more than 24.8 days behind")
)

// reading is the two answers of d. A caller outside the console's session gets both Unread, as
// GetLastInputInfo answers for the caller's own session alone.
func (d desktop) reading(within time.Duration) Reading {
	if err := d.outside(); err != nil {
		return Reading{LockedErr: err, InputErr: err}
	}
	var out Reading
	out.Locked, out.LockedErr = d.locked()
	out.Input, out.InputErr = d.input(within)
	return out
}

// outside is why the caller is not in the console's session, nil when it is.
func (d desktop) outside() error {
	switch {
	case d.sessionErr != nil:
		return d.sessionErr
	case d.console == noConsole:
		return errDetached
	case d.own != d.console:
		return errOtherSession
	}
	return nil
}

// locked is whether SessionFlags says the session is locked.
func (d desktop) locked() (Answer, error) {
	if d.flagsErr != nil {
		return Unread, d.flagsErr
	}
	switch d.flags {
	case flagLocked:
		return Yes, nil
	case flagUnlocked:
		return No, nil
	}
	return Unread, errFlagsUnknown
}

// input is whether the last input is within or less before now. The tick count is 32 bits and wraps,
// and so does the difference, so a wrap between the two changes nothing. SendInput's caller gives
// its own tick count, which can be ahead of now: the difference is then in the upper half, and is
// no idle time.
func (d desktop) input(within time.Duration) (Answer, error) {
	switch {
	case d.lastErr != nil:
		return Unread, d.lastErr
	case d.last == 0:
		return Unread, errNoInputYet
	}
	idle := d.now - d.last
	if idle > math.MaxInt32 {
		return Unread, errInputAhead
	}
	return recent(time.Duration(idle)*time.Millisecond, within)
}
