package proc

import (
	"testing"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the row starts a helper with a console of its own that no window shows, by the flag Windows takes
)

// TestStopContextEndsOnABreak: a helper with a console of its own that no window shows starts a
// stop-ctx helper in a group of its own on that console, and sends the group CTRL_BREAK_EVENT once
// it says up: the break ends StopContext's context, and the helper says so and exits 0. The
// console's close, logoff and shutdown events, which Go raises as syscall.SIGTERM, are not shown:
// CI cannot raise them.
//
// What it costs when this fails: a program stopped by Ctrl+Break or Ctrl+C on Windows dies with its
// work unsaved.
func TestStopContextEndsOnABreak(t *testing.T) {
	t.Parallel()
	said := underHelper(t, windows.CREATE_NO_WINDOW, "stop-brk")
	if _, ok := said["reached"]; !ok || len(said) != 1 {
		t.Fatalf("a break to a helper holding StopContext's context: %v, want reached", said)
	}
}
