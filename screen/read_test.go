package screen

import (
	"testing"
	"time"
)

// TestReadGivesAReasonWithEachUnreadAnswerAndWithNoOther: whatever the system it runs on says, each
// answer of Read is Yes, No or Unread, and has an error exactly when it is Unread. An hour or none to
// look back over changes nothing of that, and with none Input is Unread.
//
// What it costs when this fails: a caller that looks at the error alone takes an Unread answer, the
// zero value, for one that was read.
func TestReadGivesAReasonWithEachUnreadAnswerAndWithNoOther(t *testing.T) {
	t.Parallel()
	for _, within := range []time.Duration{time.Hour, 0} {
		got := Read(within)
		for name, a := range map[string]struct {
			answer Answer
			err    error
		}{"Locked": {got.Locked, got.LockedErr}, "Input": {got.Input, got.InputErr}} {
			if a.answer != Yes && a.answer != No && a.answer != Unread {
				t.Errorf("within %s: %s is %d, no Answer", within, name, a.answer)
			}
			if (a.err != nil) != (a.answer == Unread) {
				t.Errorf("within %s: %s is Unread %t, with a reason %t; want both or neither", within, name, a.answer == Unread, a.err != nil)
			}
		}
		if within == 0 && got.Input != Unread {
			t.Error("within 0s: Input is read; want Unread")
		}
	}
}
