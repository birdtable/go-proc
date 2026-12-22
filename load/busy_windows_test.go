package load

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// TestBusyRefusesAWindowTooShortForTheCounters: a window of 0, one below 0 and one a millisecond
// under the shortest are refused, each with the zero BusyReading and an error that names the window.
//
// What it costs when this fails: a caller that left the window out reads the counters' steps as the
// machine's load.
func TestBusyRefusesAWindowTooShortForTheCounters(t *testing.T) {
	t.Parallel()
	for _, window := range []time.Duration{0, -time.Second, minWindow - time.Millisecond} {
		if r, err := Busy(t.Context(), window); err == nil || !strings.Contains(err.Error(), "a window of "+window.String()+" ") || r != (BusyReading{}) {
			t.Errorf("Busy(%v) = %+v, %v; want the zero BusyReading and an error that names the window", window, r, err)
		}
	}
}

// TestBusyEndsWithItsCtx: a ctx that ended before the call, and one that ends a second into a window
// of an hour, end Busy as they end, with the zero BusyReading and an error that matches the ctx's
// cause. The clock is synctest's, so the hour is not waited for.
//
// What it costs when this fails: a caller that gave up still waits the whole window, or takes the
// figure of a window it cut short.
func TestBusyEndsWithItsCtx(t *testing.T) {
	t.Parallel()
	cause := errors.New("the caller gave up")
	for _, c := range []struct {
		name  string
		after time.Duration
	}{{"before the call", 0}, {"in the window", time.Second}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				ctx, end := context.WithCancelCause(t.Context())
				defer end(nil)
				if c.after == 0 {
					end(cause)
				} else {
					time.AfterFunc(c.after, func() { end(cause) })
				}
				from := time.Now()
				r, err := Busy(ctx, time.Hour)
				if waited := time.Since(from); !errors.Is(err, cause) || r != (BusyReading{}) || waited != c.after {
					t.Errorf("Busy(an hour) = %+v, %v after %v; want the zero BusyReading and the ctx's cause after %v", r, err, waited, c.after)
				}
			})
		})
	}
}

// TestBusyRefusesMoreThanOneProcessorGroup: a count of two processor groups is refused with an error
// that matches errors.ErrUnsupported and says how many there are, and a count of one is not. The count
// is planted: no machine of CI's has two.
//
// What it costs when this fails: on a machine of more than 64 processors a caller takes one group's
// load for the machine's.
func TestBusyRefusesMoreThanOneProcessorGroup(t *testing.T) {
	t.Parallel()
	if err := oneGroup(1); err != nil {
		t.Errorf("one group: %v; want no error", err)
	}
	if err := oneGroup(2); !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), "2 processor groups") {
		t.Errorf("two groups: %v; want an error that matches errors.ErrUnsupported and says 2 processor groups", err)
	}
}
