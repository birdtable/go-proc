//go:build darwin || linux || windows

package proc

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// TestCmdlinesBudgetEndsTheListingPartial reads a fake listing whose entries reach cmdlinesBudget
// exactly, kept whole, and one whose next entry, an empty argument's header alone, goes past it,
// which ends the list at the lowest pids with ErrCmdlinesBudget. A refused pid costs nothing.
func TestCmdlinesBudgetEndsTheListingPartial(t *testing.T) {
	t.Parallel()
	// budget is the doc's 64 MiB, written out, so a cmdlinesBudget raised past it fails here.
	const budget = 64 << 20
	quarter := strings.Repeat("a", budget/4-cmdlineHeader)
	read := func(pid int) ([]string, bool) {
		switch {
		case pid == 3:
			return nil, false
		case pid >= 100:
			return []string{""}, true
		default:
			return []string{quarter}, true
		}
	}
	for _, c := range []struct {
		name string
		pids []int
		want []int
		err  error
	}{
		{"at the budget", []int{5, 1, 3, 4, 2}, []int{1, 2, 4, 5}, nil},
		{"a header past it", []int{100, 5, 1, 3, 4, 2}, []int{1, 2, 4, 5}, ErrCmdlinesBudget},
		{"past it before the end", []int{7, 100, 5, 1, 4, 2}, []int{1, 2, 4, 5}, ErrCmdlinesBudget},
	} {
		list, err := listCmdlines(context.Background(), &readGate{bound: cmdlineReadBound, max: cmdlineReadsMax}, c.pids, func(pid int) func() ([]string, bool) {
			return func() ([]string, bool) { return read(pid) }
		})
		got := make([]int, 0, len(list))
		for _, e := range list {
			got = append(got, e.Pid)
		}
		if !errors.Is(err, c.err) || !slices.Equal(got, c.want) {
			t.Errorf("%s: listCmdlines kept pids %v with %v; want %v with %v",
				c.name, got, err, c.want, c.err)
		}
	}
}

// TestCmdlinesBudgetIsCountedInPidOrderAndNeverHeldPastWhateverOrderReadsEnd: a listing of pids 1
// to 6, each a quarter of the budget but pid 3, refused, whose reads end from the highest pid down,
// never holds more than the budget after any of them, and ends with pids 1, 2, 4 and 5, the lowest
// up to the budget, with ErrCmdlinesBudget and no pid named unread. The same reads ending from the
// lowest up give the same.
//
// What it costs when this fails: reads that end out of order hold every process's arguments until
// the lowest pid's read ends, so one user's forked children, which share their parent's argument
// area, cost the caller their whole size in memory; or which pids a listing keeps hangs on the order
// its reads end in, not on their pids.
func TestCmdlinesBudgetIsCountedInPidOrderAndNeverHeldPastWhateverOrderReadsEnd(t *testing.T) {
	t.Parallel()
	quarter := []string{strings.Repeat("a", cmdlinesBudget/4-cmdlineHeader)}
	pids := []int{1, 2, 3, 4, 5, 6}
	for _, c := range []struct {
		name  string
		order []int
	}{
		{"from the highest down", []int{5, 4, 3, 2, 1, 0}},
		{"from the lowest up", []int{0, 1, 2, 3, 4, 5}},
	} {
		l := newListing(slices.Clone(pids))
		for _, i := range c.order {
			l.put(i, quarter, pids[i] != 3)
			if l.held > cmdlinesBudget {
				t.Errorf("%s: the listing holds %d bytes once pid %d's read ended; want no more than the budget, %d", c.name, l.held, pids[i], cmdlinesBudget)
			}
		}
		list, err := l.end(context.Background())
		if !slices.Equal(cmdlinePids(list), []int{1, 2, 4, 5}) || !errors.Is(err, ErrCmdlinesBudget) || errors.Is(err, ErrCmdlinesUnread) {
			t.Errorf("%s: the listing ended with pids %v and %v; want 1, 2, 4 and 5, with ErrCmdlinesBudget alone", c.name, cmdlinePids(list), err)
		}
	}
}
