//go:build live

package service

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// TestTheSystemsOwnManagerAnswersCheckInEitherScope: built with -tags live, on this system's own
// manager, Check is nil for User and for System. On Linux systemctl --user, sent to a folder that is
// not there, exits as Check takes it: with the manager's real socket at /run/user/<uid> the answer could
// not be read, and with no socket anywhere it is ErrNotRunning. On macOS a uid no account has, so with
// no login session, is ErrNotRunning, which holds launchctl's exit code of 112, a number no document
// gives, to what this macOS exits with. On a system with no manager Check is ErrAbsent.
//
// What it costs when this fails: the fakes of the other tests answer as the real tools do not, so
// Check says a manager is down that runs, or a macOS that changed its exit code makes every no an
// error.
func TestTheSystemsOwnManagerAnswersCheckInEitherScope(t *testing.T) {
	t.Parallel()
	h, run := here(), realTool()
	if h.goos == "linux" {
		// testkit has pointed XDG_RUNTIME_DIR at a folder of its own, so the runner names the real one.
		run = realTool("XDG_RUNTIME_DIR=/run/user/" + strconv.Itoa(os.Getuid()))
	}
	for _, s := range []Scope{User, System} {
		if err := Check(t.Context(), s, run); hasTool(h.goos) != (err == nil) || hasTool(h.goos) == errors.Is(err, ErrAbsent) {
			t.Errorf("Check of scope %d on %s: %v", s, h.goos, err)
		}
	}
	switch h.goos {
	case "linux":
		// Not a folder of the test's: its path is longer than a socket's may be, which is another failure.
		none := filepath.Join("/run/user", strconv.Itoa(os.Getuid()), "none")
		lost := realTool("XDG_RUNTIME_DIR="+none, "DBUS_SESSION_BUS_ADDRESS=unix:path="+filepath.Join(none, "bus"))
		if err := managerRuns(t.Context(), h, User, lost); err == nil || errors.Is(err, ErrNotRunning) {
			t.Errorf("a systemctl that reaches no manager while the user's runs: %v, want an answer that could not be read", err)
		}
		h.private = []string{filepath.Join(none, "systemd", "private")}
		if err := managerRuns(t.Context(), h, User, lost); !errors.Is(err, ErrNotRunning) {
			t.Errorf("a systemctl that reaches no manager, with no socket: %v, want ErrNotRunning", err)
		}
	case "darwin":
		h.uid = 99999
		if err := managerRuns(t.Context(), h, User, run); !errors.Is(err, ErrNotRunning) {
			t.Errorf("a uid with no login session: %v, want ErrNotRunning", err)
		}
	}
}
