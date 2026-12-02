//go:build windows

package proc

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// besideSession is a session reader that answers the session after this process's, as a process of
// another session reads it: CI runs one session, so session B is this reader behind the seam proc
// reads the session through.
func besideSession(t *testing.T) (sessionReader, uint32, uint32) {
	t.Helper()
	here, err := thisSession()
	if err != nil {
		t.Fatal(err)
	}
	other := here + 1
	return func() (uint32, error) { return other, nil }, here, other
}

// sessionReads are Stop, Interrupt, Usage and Pids of an id, each with the session read by here and a
// killer that counts each job it ends.
func sessionReads(here sessionReader, calls *atomic.Int32) []struct {
	name string
	read func(TreeID) error
} {
	return []struct {
		name string
		read func(TreeID) error
	}{
		{"Stop", func(id TreeID) error { return stopTree(id, countedIn(calls, here)) }},
		{"Interrupt", func(id TreeID) error { return interruptTree(id, countedIn(calls, here)) }},
		{"Usage", func(id TreeID) error { _, err := usageIn(id, here); return err }},
		{"Pids", func(id TreeID) error { _, err := pidsIn(id, here); return err }},
	}
}

// TestATreeIDFromAnotherSessionIsErrOtherSessionAndTheTreeRunsOn: an id session A gave, read in
// session B, is ErrOtherSession to Stop, Interrupt, Usage and Pids, which is ErrStale too and names
// both sessions; no job is ended, and the tree is alive afterwards. An id of another session whose
// job no one has is ErrOtherSession too, not ErrStale alone: the session is checked before any job is
// opened.
//
// What it costs when this fails: a service or an ssh login told a tree is gone when it runs on in the
// user's session, with no word of why, and starts it again beside itself; or a call opens a name in a
// session's namespace the id was never given in, and acts on another session's job.
func TestATreeIDFromAnotherSessionIsErrOtherSessionAndTheTreeRunsOn(t *testing.T) {
	t.Parallel()
	b, here, other := besideSession(t)
	tree, r := treeHelper(t, "hold")
	t.Cleanup(func() { _ = Stop(tree.ID) })
	lines(t, r, 2)
	nobody := TreeID(strconv.FormatUint(uint64(here), 10) + ":" + randomName())
	var calls atomic.Int32
	for _, id := range []TreeID{tree.ID, nobody} {
		for _, c := range sessionReads(b, &calls) {
			err := c.read(id)
			if !errors.Is(err, ErrOtherSession) || !errors.Is(err, ErrStale) {
				t.Errorf("%s(%q) read in session %d: %v, want ErrOtherSession and ErrStale", c.name, id, other, err)
				continue
			}
			if msg := err.Error(); !strings.Contains(msg, "session "+strconv.FormatUint(uint64(here), 10)) || !strings.Contains(msg, "session "+strconv.FormatUint(uint64(other), 10)) {
				t.Errorf("%s(%q): %q, want both sessions, %d and %d, named", c.name, id, msg, here, other)
			}
		}
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("reads in another session ended %d jobs, want none", n)
	}
	pids, err := Pids(tree.ID)
	if err != nil || !slices.Contains(pids, tree.Leader.Pid()) {
		t.Errorf("Pids(%q) in its own session after the reads: %v, %v, want the leader %d alive in it", tree.ID, pids, err, tree.Leader.Pid())
	}
	if err := Stop(tree.ID); err != nil {
		t.Fatalf("Stop(%q) in its own session: %v, want the tree still there and ended", tree.ID, err)
	}
	drained(t, "the tree's leader and grandchild, once stopped", r)
}

// TestATreeIDWithoutASessionIsRefusedAndTheTreeRunsOn: Start gives an id of this process's session, a
// colon and the job's name; the job's name alone, an id in the form versions before the session
// gave, is refused with errTreeID by Stop, Interrupt, Usage and Pids, though it is a live tree's
// name in this very session: it is read as no session's. No job is ended, and the tree is alive
// afterwards.
//
// What it costs when this fails: an id with no session is read as the caller's own, so one a
// process of another session kept from an earlier version opens a name in the caller's namespace
// it was never given in, and the session check is passed by leaving the session out.
func TestATreeIDWithoutASessionIsRefusedAndTheTreeRunsOn(t *testing.T) {
	t.Parallel()
	here, err := thisSession()
	if err != nil {
		t.Fatal(err)
	}
	tree, r := treeHelper(t, "hold")
	t.Cleanup(func() { _ = Stop(tree.ID) })
	lines(t, r, 2)
	session, name, cut := strings.Cut(string(tree.ID), ":")
	if !cut || session != strconv.FormatUint(uint64(here), 10) || !treeName(name) {
		t.Fatalf("Start's id %q, want this process's session %d, a colon, then a job's name", tree.ID, here)
	}
	old := TreeID(name)
	var calls atomic.Int32
	for _, c := range sessionReads(thisSession, &calls) {
		if err := c.read(old); !errors.Is(err, errTreeID) || errors.Is(err, ErrStale) {
			t.Errorf("%s(%q), the id without its session: %v, want errTreeID alone", c.name, old, err)
		}
	}
	for _, err := range []error{Stop(old), Interrupt(old)} {
		if !errors.Is(err, errTreeID) {
			t.Errorf("Stop or Interrupt(%q), the id without its session: %v, want errTreeID", old, err)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("the id without its session ended %d jobs, want none", n)
	}
	if pids, err := Pids(tree.ID); err != nil || !slices.Contains(pids, tree.Leader.Pid()) {
		t.Errorf("Pids(%q) after the id without its session: %v, %v, want the leader %d alive in it", tree.ID, pids, err, tree.Leader.Pid())
	}
	if err := Stop(tree.ID); err != nil {
		t.Fatalf("Stop(%q): %v, want the tree still there and ended", tree.ID, err)
	}
	drained(t, "the tree's leader and grandchild, once stopped", r)
}

// TestATreeIDWithAMalformedSessionIsRefusedAsOneStartDoesNotGive: an id whose part before the colon is
// not a session id in decimal, with no sign, no space and no leading zero, below 2^32, is refused
// with errTreeID by Stop, Interrupt, Usage and Pids, though the job's name after it is a live tree's;
// no job is ended, and the tree runs on.
//
// What it costs when this fails: an id the system never gave is read as one of some session, and a
// caller's text reaches a job by a session part that means nothing, or two spellings of one session
// pass where only one is given.
func TestATreeIDWithAMalformedSessionIsRefusedAsOneStartDoesNotGive(t *testing.T) {
	t.Parallel()
	tree, r := treeHelper(t, "hold")
	t.Cleanup(func() { _ = Stop(tree.ID) })
	lines(t, r, 2)
	session, name, _ := strings.Cut(string(tree.ID), ":")
	ids := []TreeID{
		TreeID(":" + name), TreeID("x:" + name), TreeID("0" + session + ":" + name), TreeID("-" + session + ":" + name),
		TreeID("+" + session + ":" + name), TreeID(" " + session + ":" + name), TreeID(session + " :" + name),
		TreeID("4294967296:" + name), TreeID(session + ":" + session + ":" + name), TreeID(session + "::" + name),
		TreeID(session + ":" + strings.ToUpper(name)), TreeID(session + ":"), TreeID(session + ":4242.17"),
	}
	var calls atomic.Int32
	for _, id := range ids {
		for _, c := range sessionReads(thisSession, &calls) {
			if err := c.read(id); !errors.Is(err, errTreeID) {
				t.Errorf("%s(%q) = %v, want errTreeID", c.name, id, err)
			}
		}
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("malformed ids ended %d jobs, want none", n)
	}
	if u, err := Usage(tree.ID); err != nil || u.Live < 1 {
		t.Errorf("Usage(%q) after the malformed ids: %+v, %v, want the tree live", tree.ID, u, err)
	}
	if err := Stop(tree.ID); err != nil {
		t.Fatalf("Stop(%q): %v, want the tree still there and ended", tree.ID, err)
	}
	drained(t, "the tree's leader and grandchild, once stopped", r)
}
