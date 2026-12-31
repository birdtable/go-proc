package service

import (
	"context"
	"errors"
	"testing"

	"github.com/birdtable/go-proc/proc"
)

// TestAMoveOnWindowsIsUnsupportedAndRunsNothing: Move of a Windows plan is an error that matches
// errors.ErrUnsupported, and on a system with no manager one that matches ErrAbsent, with no tool run.
//
// What it costs when this fails: a caller on Windows is told that a task was moved when it was not, or
// cannot tell that it must install the task again itself.
func TestAMoveOnWindowsIsUnsupportedAndRunsNothing(t *testing.T) {
	t.Parallel()
	for goos, want := range map[string]error{"windows": errors.ErrUnsupported, "plan9": ErrAbsent} {
		p := plans(t.TempDir())["windows"]
		moved, err := move(t.Context(), hostOf(goos), p, p, func(_ context.Context, argv []string) ([]byte, int, error) {
			t.Errorf("%s: Move ran %q", goos, argv)
			return nil, 0, nil
		})
		if moved || !errors.Is(err, want) {
			t.Errorf("%s: Move gave %t, %v; want false and %v", goos, moved, err, want)
		}
	}
}

// TestACallerThatEndsWithTheServiceIsTold: a process ends with a service's program when it is that
// program, runs beneath it at any depth, or is in its process group, and not when it is beside it, above
// it, or in a table that does not list the program; a ring of parents ends the search.
//
// What it costs when this fails: a move ends the program that makes it once the service is down, and
// nothing is left to start it from the new place.
func TestACallerThatEndsWithTheServiceIsTold(t *testing.T) {
	t.Parallel()
	const self, service = 40, 20
	for _, r := range []struct {
		name  string
		procs map[int]proc.Proc
		pid   int
		want  bool
	}{
		{"the program", map[int]proc.Proc{self: {PPID: 1, Group: self}}, self, true},
		{"its child", map[int]proc.Proc{service: {PPID: 1, Group: service}, self: {PPID: service, Group: self}}, service, true},
		{"its grandchild", map[int]proc.Proc{service: {PPID: 1, Group: service}, 30: {PPID: service, Group: 30}, self: {PPID: 30, Group: self}}, service, true},
		{"in its group", map[int]proc.Proc{service: {PPID: 1, Group: service}, self: {PPID: 1, Group: service}}, service, true},
		{"beside it", map[int]proc.Proc{service: {PPID: 1, Group: service}, self: {PPID: 1, Group: self}}, service, false},
		{"above it", map[int]proc.Proc{service: {PPID: self, Group: service}, self: {PPID: 1, Group: self}}, service, false},
		{"no group known", map[int]proc.Proc{service: {PPID: 1}, self: {PPID: 1}}, service, false},
		{"a program not listed", map[int]proc.Proc{self: {PPID: 1, Group: self}}, service, false},
		{"a ring of parents", map[int]proc.Proc{service: {PPID: 1, Group: service}, 30: {PPID: self, Group: 30}, self: {PPID: 30, Group: self}}, service, false},
	} {
		if got := endsWith(r.procs, self, r.pid); got != r.want {
			t.Errorf("%s: the caller ends with the service: %t, want %t", r.name, got, r.want)
		}
	}
}
