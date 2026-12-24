package screen

import (
	"errors"
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the lock and the last input are read by wtsapi32's, user32's and kernel32's calls, in x/sys alone
)

// wtsSessionInfoEx is wtsapi32.h's WTSSessionInfoEx, the class of WTSQuerySessionInformationW that
// gives a WTSINFOEXW.
const wtsSessionInfoEx = 25

// sessionInfo is the head of wtsapi32.h's WTSINFOEXW, up to its first level's SessionFlags. The
// account's name and domain come after it in what Windows gives, and are left out here so that
// nothing reads them.
type sessionInfo struct {
	level     uint32
	_         uint32 // the union after Level is aligned to 8 bytes
	sessionID uint32
	_         int32 // SessionState
	flags     int32
}

// lastInputInfo is winuser.h's LASTINPUTINFO.
type lastInputInfo struct {
	size uint32
	time uint32
}

// read asks Windows for the caller's session, the console's, and the two figures.
func read(within time.Duration) Reading {
	return readDesktop().reading(within)
}

// readDesktop reads the lock and the last input only for a caller in the console's session.
func readDesktop() desktop {
	d := desktop{console: windows.WTSGetActiveConsoleSessionId()}
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &d.own); err != nil {
		d.sessionErr = fmt.Errorf("ProcessIdToSessionId: %w", err)
	}
	if d.outside() != nil {
		return d
	}
	d.flags, d.flagsErr = sessionFlags(d.own)
	d.last, d.lastErr = lastInput()
	// GetTickCount's 32 bits are the low half of the count DurationSinceBoot reads.
	d.now = uint32(windows.DurationSinceBoot().Milliseconds()) //nolint:gosec // G115: cut to 32 bits, as dwTime is
	return d
}

// sessionFlags is the SessionFlags of session id. An answer that is short, of another level or for
// another session is refused.
func sessionFlags(id uint32) (int32, error) {
	var info *sessionInfo
	var size uint32
	query := windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSQuerySessionInformationW")
	if err := query.Find(); err != nil {
		return 0, fmt.Errorf("WTSQuerySessionInformationW: %w", err)
	}
	// The first argument, 0, is WTS_CURRENT_SERVER_HANDLE.
	r, _, err := query.Call(0, uintptr(id), wtsSessionInfoEx, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&size))) //nolint:gosec // G103: the call sets the pointer and the size, by their addresses
	if r == 0 {
		return 0, fmt.Errorf("WTSQuerySessionInformationW: %w", err)
	}
	if info == nil {
		return 0, errors.New("WTSQuerySessionInformationW gives nothing")
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(info))) //nolint:gosec // G103: the memory Windows gave, handed back by its address
	if uintptr(size) < unsafe.Sizeof(*info) || info.level != 1 || info.sessionID != id {
		return 0, errors.New("WTSQuerySessionInformationW gives no WTSINFOEX of level 1 for the session asked for")
	}
	return info.flags, nil
}

// lastInput is the tick count at the last input of the caller's session.
func lastInput() (uint32, error) {
	info := lastInputInfo{size: uint32(unsafe.Sizeof(lastInputInfo{}))}
	get := windows.NewLazySystemDLL("user32.dll").NewProc("GetLastInputInfo")
	if err := get.Find(); err != nil {
		return 0, fmt.Errorf("GetLastInputInfo: %w", err)
	}
	if r, _, err := get.Call(uintptr(unsafe.Pointer(&info))); r == 0 { //nolint:gosec // G103: the call fills the struct Windows defines, by its address
		return 0, fmt.Errorf("GetLastInputInfo: %w", err)
	}
	return info.time, nil
}
