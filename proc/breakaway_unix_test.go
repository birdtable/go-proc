//go:build unix

package proc

import (
	"errors"
	"testing"
)

// TestBreakawayChangesNothingOnUnix: a run with AllowBreakaway is run, and one with Limits beside it
// is not refused for it; a tree started with Detached.Breakaway and Detached.AllowBreakaway is started
// and stopped by its id.
//
// What it costs when this fails: a program that sets the fields for Windows, as their docs say it
// may, is refused on a system where they mean nothing.
func TestBreakawayChangesNothingOnUnix(t *testing.T) {
	t.Parallel()
	c := helperCmd(t, "write", "3", "0", "exit")
	c.AllowBreakaway = true
	if res, err := Run(t.Context(), c); err != nil || res.Code != 0 || string(res.Stdout) != "ooo" {
		t.Errorf("a run with AllowBreakaway: %v, Code %d, stdout %q, want ooo and 0", err, res.Code, res.Stdout)
	}
	c.Limits = Limits{TreeMemory: treeLimit} // held on Linux; a Unix that holds no limit refuses it either way
	with := c.refused()
	c.AllowBreakaway = false
	if without := c.refused(); !errors.Is(with, without) {
		t.Errorf("AllowBreakaway with TreeMemory: %v, want %v as without it", with, without)
	}
	if treeIDHere != idGroup {
		return // a tree cannot be named on this Unix, so Start starts none
	}
	tree, err := Start(Detached{Path: c.Path, Args: []string{helperMode + "hold"}, Breakaway: true, AllowBreakaway: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := Stop(tree.ID); err != nil {
		t.Errorf("Stop of a tree started with both fields: %v", err)
	}
	if _, err := tree.Leader.Wait(); err != nil {
		t.Errorf("the leader's wait: %v", err)
	}
}
