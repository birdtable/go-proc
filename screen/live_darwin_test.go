//go:build live

package screen

import (
	"os/user"
	"strings"
	"testing"
	"time"
)

// TestLiveBothAnswersAreReadOnMacOS: on a Mac with a session on its console, as CI's has, Read gives
// both answers. It logs whether that session has CGSSessionScreenIsLocked, whether IOConsoleLocked
// is a boolean and which answers were read, and nothing else of the registry: no name, no id and no
// idle time. No reason, should there be one, names the account.
//
// What it costs when this fails: a call, a key or a type is not what the package takes it for, and
// on every Mac both answers are Unread.
func TestLiveBothAnswersAreReadOnMacOS(t *testing.T) {
	t.Parallel()
	r := readRegistry()
	if s, err := r.console(); err == nil {
		t.Logf("the console's session has CGSSessionScreenIsLocked: %t; IOConsoleLocked is a boolean: %t", s.locked.kind != absent, r.flag.kind == boolean)
	}
	got := Read(time.Hour)
	t.Logf("Locked is read: %t; Input is read: %t", got.Locked != Unread, got.Input != Unread)
	me, err := user.Current()
	if err != nil {
		t.Fatal("the account's name can't be read, so the reasons can't be checked for it")
	}
	for name, err := range map[string]error{"Locked": got.LockedErr, "Input": got.InputErr} {
		switch {
		case err == nil:
		case strings.Contains(err.Error(), me.Username):
			t.Errorf("%s is Unread, and its reason names the account", name)
		default:
			t.Errorf("%s is Unread: %v", name, err)
		}
	}
}
