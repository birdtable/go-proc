package proc_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// elevatedBySystem is whoami /groups's answer: whether it lists the token's mandatory label as High
// (S-1-16-12288) or System (S-1-16-16384), the levels of an elevated token, read by its SID, which no
// display language changes. whoami is run by its path in the system folder: a PATH may find another
// first, as windows-latest's finds Git's GNU whoami, which takes no /groups.
func elevatedBySystem(t *testing.T) bool {
	t.Helper()
	root := os.Getenv("SystemRoot")
	if root == "" {
		t.Fatal("SystemRoot is not set, so the system's whoami cannot be found")
	}
	out := systemSays(t, filepath.Join(root, "System32", "whoami.exe"), "/groups", "/fo", "csv", "/nh")
	return strings.Contains(out, `"S-1-16-12288"`) || strings.Contains(out, `"S-1-16-16384"`)
}
