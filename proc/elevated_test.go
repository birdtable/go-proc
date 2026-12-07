package proc_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/birdtable/go-proc/proc"
)

// elevatedBySystem is the system's own tool's answer to whether a child of this process runs with
// the full rights it inherits: id -u prints 0 on Unix, and on Windows whoami /groups lists the
// token's mandatory label as High (S-1-16-12288) or System (S-1-16-16384), the levels of an elevated
// token, read by its SID, which no display language changes. Windows' whoami is run by its path in
// the system folder: a PATH may find another first, as windows-latest's finds Git's GNU whoami,
// which takes no /groups.
func elevatedBySystem(t *testing.T) bool {
	t.Helper()
	if runtime.GOOS == "windows" {
		root := os.Getenv("SystemRoot")
		if root == "" {
			t.Fatal("SystemRoot is not set, so the system's whoami cannot be found")
		}
		whoami := filepath.Join(root, "System32", "whoami.exe")
		out, err := exec.CommandContext(t.Context(), whoami, "/groups", "/fo", "csv", "/nh").CombinedOutput()
		if err != nil {
			t.Fatalf("%s /groups: %v: %s", whoami, err, out)
		}
		return strings.Contains(string(out), `"S-1-16-12288"`) || strings.Contains(string(out), `"S-1-16-16384"`)
	}
	out, err := exec.CommandContext(t.Context(), "id", "-u").Output()
	if err != nil {
		t.Fatalf("id -u: %v", err)
	}
	return strings.TrimSpace(string(out)) == "0"
}

// TestElevatedIsTheSystemsOwnAnswer: Elevated gives what the system's own tool says of the process:
// on Unix whether id -u prints 0, and on Windows whether whoami /groups lists the token's mandatory
// label as High or System, an elevated token's. CI's runners hold both answers: Linux's and macOS's
// run the suite as a user who is not root, and Windows' as an administrator whose token is elevated.
//
// What it costs when this fails: a caller takes itself for root or elevated when it is not, and acts
// as the computer's administrator, or refuses work it may do.
func TestElevatedIsTheSystemsOwnAnswer(t *testing.T) {
	t.Parallel()
	if got, want := proc.Elevated(), elevatedBySystem(t); got != want {
		t.Errorf("Elevated() = %t; the system's own tool says %t", got, want)
	}
}
