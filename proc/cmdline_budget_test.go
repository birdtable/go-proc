//go:build darwin || linux || windows

package proc

import (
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
		list, err := listCmdlines(&readGate{bound: cmdlineReadBound, max: cmdlineReadsMax}, c.pids, func(pid int) func() ([]string, bool) {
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
