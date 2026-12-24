package screen

import (
	"testing"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the caller's own session, which the real calls are asked about
)

// TestTheWindowsCallsAnswerForTheCallersOwnSession: WTSQuerySessionInformationW gives this process's
// own session a WTSINFOEX of level 1 that names that session, with flags the documentation has, and
// GetLastInputInfo answers, whether or not the session is the console's.
//
// What it costs when this fails: the struct is read at the wrong offsets, or a DLL lacks the call,
// and on every Windows machine Read gives Unread or another field's value as the lock.
func TestTheWindowsCallsAnswerForTheCallersOwnSession(t *testing.T) {
	t.Parallel()
	var own uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &own); err != nil {
		t.Fatal(err)
	}
	flags, err := sessionFlags(own)
	if err != nil {
		t.Fatal(err)
	}
	if flags != flagLocked && flags != flagUnlocked && flags != -1 {
		t.Error("the session's flags are none of the three wtsapi32.h has")
	}
	if _, err := lastInput(); err != nil {
		t.Error(err)
	}
}
