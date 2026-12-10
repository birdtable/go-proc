package proc

import (
	"errors"
	"fmt"
	"testing"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: a thread's nice is read by getpriority on its thread id, in x/sys alone
)

// ownPriority is the nice of the thread that calls it: getpriority's PRIO_PROCESS of 0 is the
// calling thread's on Linux, where it gives 20 less the nice.
func ownPriority() (int, error) {
	raw, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
	if err != nil {
		return 0, fmt.Errorf("getpriority: %w", err)
	}
	return 20 - raw, nil
}

// TestALowStartWhoseThreadCannotLowerItsNiceStartsNothing: lowered reads the thread's nice by its
// id, sets it to lowNice of it, and only then starts; where the read or the set fails, it starts
// nothing and its error wraps ErrRefused and ErrNotHeld.
//
// What it costs when this fails: a start whose nice was never lowered runs the program at the
// caller's priority, the one thing PriorityLow promises it does not; or the nice is set from
// getpriority's raw figure, 20 less the nice, and lands elsewhere than asked.
func TestALowStartWhoseThreadCannotLowerItsNiceStartsNothing(t *testing.T) {
	t.Parallel()
	failed := unix.EPERM
	for name, r := range map[string]struct {
		raw            int
		getErr, setErr error
		set, started   bool
	}{
		"the read fails":  {raw: -1, getErr: failed},
		"the set fails":   {raw: 20, setErr: failed, set: true},
		"nice 0":          {raw: 20, set: true, started: true},
		"nice 15, capped": {raw: 5, set: true, started: true},
	} {
		var setTo, setWho int
		set, started := false, false
		err := lowered(4242, func(which, who int) (int, error) {
			if which != unix.PRIO_PROCESS || who != 4242 {
				t.Errorf("%s: read of %d, %d, want PRIO_PROCESS and the thread", name, which, who)
			}
			return r.raw, r.getErr
		}, func(_, who, prio int) error {
			set, setWho, setTo = true, who, prio
			return r.setErr
		}, func() error {
			started = true
			return nil
		})
		if set != r.set || started != r.started || (err != nil) == r.started {
			t.Errorf("%s: set %v, started %v, %v; want set %v and started %v", name, set, started, err, r.set, r.started)
		}
		if err != nil && (!errors.Is(err, ErrNotHeld) || !errors.Is(err, ErrRefused) || !errors.Is(err, failed)) {
			t.Errorf("%s: %v, want it to wrap ErrNotHeld, ErrRefused and the call's error", name, err)
		}
		if r.set && (setWho != 4242 || setTo != lowNice(20-r.raw)) {
			t.Errorf("%s: set thread %d to %d, want 4242 to %d", name, setWho, setTo, lowNice(20-r.raw))
		}
	}
}
