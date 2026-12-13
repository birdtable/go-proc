package proc

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestCmdlinesReadsThisProcessAndARunsChildArgumentForArgument: Cmdlines holds this test binary with
// os.Args, and a helper Run starts, with an argument that holds a space and an empty one last, with
// the Path and arguments the run gave, each exact; no pid twice, in order of pid. A helper that ran
// and was reaped before the list is in none of it, by an argument it alone was given, and fails
// nothing. On a system Table does not read, Cmdlines is an error that wraps errors.ErrUnsupported,
// and no list.
//
// What it costs when this fails: a caller that finds its own launches by an argument, as skein does
// by a session's id, misses one that runs, splits one argument in two or drops an empty one, and
// takes another process for its launch or starts a second; or one process that ends while the list
// is read fails every caller's list.
func TestCmdlinesReadsThisProcessAndARunsChildArgumentForArgument(t *testing.T) {
	t.Parallel()
	if !tableHere {
		if list, err := Cmdlines(); !errors.Is(err, errors.ErrUnsupported) || list != nil {
			t.Errorf("Cmdlines where no table is read: %d entries, %v; want errors.ErrUnsupported and none", len(list), err)
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mark := "cmdlines-gone-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	gone := &process{Path: exe, Args: []string{exe, helperMode + "argv", mark}}
	if err := startTestProcess(gone); err != nil {
		t.Fatal(err)
	}
	if err := gone.Wait(); err != nil {
		t.Fatal(err)
	}

	c := helperCmd(t, "pid-hold", "a b", "")
	want := slices.Concat([]string{c.Path}, c.Args)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, w := io.Pipe()
	c.Stdout = w
	type read struct {
		pid  int
		list []Cmdline
		err  error
	}
	got := make(chan read, 1)
	go func() {
		var o read
		line, err := bufio.NewReader(r).ReadString('\n')
		if o.pid, o.err = strconv.Atoi(strings.TrimSpace(line)); err != nil {
			o.err = err
		}
		if o.err == nil {
			o.list, o.err = Cmdlines()
		}
		got <- o
		cancel()
		_, _ = io.Copy(io.Discard, r)
	}()
	_, ran := Run(ctx, c)
	_ = w.Close()
	o := <-got
	if o.err != nil {
		t.Fatalf("the helper's pid, then Cmdlines (the run: %v): %v", ran, o.err)
	}

	byPid := make(map[int][]string, len(o.list))
	for i, e := range o.list {
		if _, twice := byPid[e.Pid]; twice || e.Pid < 1 || i > 0 && e.Pid < o.list[i-1].Pid {
			t.Errorf("Cmdlines' entry %d is pid %d after pid %d; want each pid once, 1 or more, in order", i, e.Pid, o.list[max(i-1, 0)].Pid)
		}
		byPid[e.Pid] = e.Argv
		if slices.Contains(e.Argv, mark) {
			t.Errorf("Cmdlines holds pid %d, %q, the reaped helper's argument; want none of it", e.Pid, e.Argv)
		}
	}
	if me, ok := byPid[os.Getpid()]; !slices.Equal(me, os.Args) {
		t.Errorf("Cmdlines of this process, %d: %q (listed %v); want os.Args, %q", os.Getpid(), me, ok, os.Args)
	}
	if child, ok := byPid[o.pid]; !slices.Equal(child, want) {
		t.Errorf("Cmdlines of the run's helper, %d: %q (listed %v); want %q", o.pid, child, ok, want)
	}
}

// TestCmdlinesContextListsThisProcessWithItsArguments: CmdlinesContext with a minute's deadline holds
// this test binary with os.Args, each pid once, in order of pid, with no error; with a context
// already cancelled, it is no list and context.Canceled. On a system Table does not read, it is an
// error that wraps errors.ErrUnsupported, and no list.
//
// What it costs when this fails: a caller that bounds its listing by its own context, as skein's
// start does, misses its own launches, or reads a context that ended as a listing that held every
// process.
func TestCmdlinesContextListsThisProcessWithItsArguments(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if !tableHere {
		if list, err := CmdlinesContext(ctx); !errors.Is(err, errors.ErrUnsupported) || list != nil {
			t.Errorf("CmdlinesContext where no table is read: %d entries, %v; want errors.ErrUnsupported and none", len(list), err)
		}
		return
	}
	list, err := CmdlinesContext(ctx)
	if err != nil {
		t.Fatalf("CmdlinesContext with a minute's deadline: %v", err)
	}
	var me []string
	for i, e := range list {
		if i > 0 && e.Pid <= list[i-1].Pid {
			t.Errorf("CmdlinesContext's entry %d is pid %d after pid %d; want each pid once, in order", i, e.Pid, list[i-1].Pid)
		}
		if e.Pid == os.Getpid() {
			me = e.Argv
		}
	}
	if !slices.Equal(me, os.Args) {
		t.Errorf("CmdlinesContext of this process, %d: %q; want os.Args, %q", os.Getpid(), me, os.Args)
	}
	ended, end := context.WithCancel(t.Context())
	end()
	if list, err := CmdlinesContext(ended); list != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("CmdlinesContext with a context already cancelled: %d entries, %v; want none and context.Canceled", len(list), err)
	}
}
