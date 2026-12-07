//go:build !windows

package proc_test

import (
	"strings"
	"testing"
)

// elevatedBySystem is id -u's answer: whether it prints 0, root's user id. id is run by its path,
// /usr/bin/id, where Linux, macOS and the BSDs put it.
func elevatedBySystem(t *testing.T) bool {
	t.Helper()
	return strings.TrimSpace(systemSays(t, "/usr/bin/id", "-u")) == "0"
}
