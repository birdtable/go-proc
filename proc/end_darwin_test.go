package proc

import (
	"bufio"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the benchmarks read the table by the kern.proc.all sysctl, whose struct is in x/sys alone
)

// tableTarget is the process table the end's benchmarks run at: sleepers are started until the
// table holds about this many processes, as a busy Mac's does.
const tableTarget = 1000

// BenchmarkGroupEnd: the end of one child's group on macOS, at a table of about tableTarget
// processes: from the child's exit, unreaped, to its reap (group.wait), which lists the group
// before its stop, at its stop, after it and at its kill. Each listing asks the kernel, which
// walks every process under its lock, so the cost grows with the table, not the group. procs is
// the table the run had.
func BenchmarkGroupEnd(b *testing.B) {
	procs := sleepers(b, tableTarget)
	for b.Loop() {
		b.StopTimer()
		cmd := prepare(b.Context(), Cmd{Path: "/usr/bin/true"}, Bare())
		g, err := grouped(cmd, 0, drainWait, Limits{}, nil, false)
		if err != nil {
			b.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			b.Fatal(err)
		}
		if err := g.exited(cmd.Process.Pid); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if killed, waited := g.wait(); waited != nil || g.leftOver() {
			b.Fatalf("a child that exits 0 alone: %v, %v, left %v, want its exit 0 and nothing left", killed, waited, g.leftOver())
		}
	}
	b.ReportMetric(float64(procs), "procs")
}

// BenchmarkGroupListing: one listing of a group of one process, an exited leader not yet reaped,
// as each listing of an end finds it, at a table of about tableTarget processes.
func BenchmarkGroupListing(b *testing.B) {
	procs := sleepers(b, tableTarget)
	cmd := prepare(b.Context(), Cmd{Path: "/usr/bin/true"}, Bare())
	if _, err := grouped(cmd, 0, drainWait, Limits{}, nil, false); err != nil {
		b.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = cmd.Wait() })
	pgid := cmd.Process.Pid
	if err := exited(pgid); err != nil {
		b.Fatal(err)
	}
	b.Run("x/sys-two-calls", func(b *testing.B) {
		for b.Loop() {
			if m, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pgid); err != nil || len(m) != 1 {
				b.Fatalf("the group of an exited leader: %v, %v, want the leader alone", len(m), err)
			}
		}
		b.ReportMetric(float64(procs), "procs")
	})
	b.Run("groupMembers", func(b *testing.B) {
		for b.Loop() {
			if m, err := groupMembers(pgid); err != nil || len(m) != 1 {
				b.Fatalf("the group of an exited leader: %v, %v, want the leader alone", m, err)
			}
		}
		b.ReportMetric(float64(procs), "procs")
	})
	b.Run("kern.proc.pid", func(b *testing.B) {
		for b.Loop() {
			if _, err := unix.SysctlKinfoProc("kern.proc.pid", pgid); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(procs), "procs")
	})
}

// sleepers starts sleeping processes until the table holds about want, kills and reaps them as b
// ends, and gives the table's size then.
func sleepers(b *testing.B, want int) int {
	b.Helper()
	have := tableSize(b)
	for ; have < want; have++ {
		s := &process{Path: "/bin/sleep", Args: []string{"sleep", "3600"}}
		if err := startTestProcess(s); err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() {
			_ = endTestProcess(s)
			_ = s.Wait()
		})
	}
	return tableSize(b)
}

// tableSize is how many processes the table holds, by kern.proc.all.
func tableSize(b *testing.B) int {
	b.Helper()
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		b.Fatal(err)
	}
	return len(all)
}

// TestAGroupPastItsBufferIsListedWhole: a group of more processes than groupMembers' buffer holds,
// a shell and groupFits+2 sleeps it started, is listed whole, every pid the two-call listing of
// x/sys gives and no other: the kernel answers a buffer too small ENOMEM, and pgrpInto then
// probes for the size and asks again, never taking the part that fit as the group.
//
// What it costs when this fails: an end lists a group of a few processes as its first few, and
// one past them is in no listing: never killed again where a kill misses it, nor read as left.
func TestAGroupPastItsBufferIsListedWhole(t *testing.T) {
	t.Parallel()
	pgid, want := grownGroup(t)
	members, err := groupMembers(pgid)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]int, 0, len(members))
	for _, m := range members {
		got = append(got, m.pid)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("groupMembers of a group past its buffer: %v, want %v", got, want)
	}
	if one, err := pgrpInto(pgid, make([]unix.KinfoProc, 1), listTries); err != nil || !slices.Equal(kinfoPids(one), want) {
		t.Errorf("pgrpInto from a buffer of one: %v (%v), want %v", kinfoPids(one), err, want)
	}
}

// TestAListingPastItsTriesIsListedAsXSysListsIt: a listing that runs out of its tries, here one
// try from a buffer of one, which the kernel answers ENOMEM, gives the group whole, by x/sys's
// listing, which asks again with no end, and no error.
//
// What it costs when this fails: a group a member keeps growing during the end, by forking hard,
// gives a listing that fails, and seenIn, which reads a failed listing as adding nothing, adds no
// process to seen at the stop or the kill: a process mid-exec there is not killed again.
func TestAListingPastItsTriesIsListedAsXSysListsIt(t *testing.T) {
	t.Parallel()
	pgid, want := grownGroup(t)
	procs, err := pgrpInto(pgid, make([]unix.KinfoProc, 1), 1)
	if err != nil || !slices.Equal(kinfoPids(procs), want) {
		t.Errorf("pgrpInto past its one try: %v (%v), want %v and no error", kinfoPids(procs), err, want)
	}
}

// grownGroup starts a group past groupMembers' buffer, a shell and groupFits+2 sleeps it started,
// ends it as t ends, and gives its pgid and its pids, sorted, as x/sys's two-call listing gives
// them.
func grownGroup(t *testing.T) (int, []int) {
	t.Helper()
	script := strings.Repeat("sleep 600 & ", groupFits+2) + "echo ready; read x || :"
	cmd := prepare(t.Context(), Cmd{Path: "/bin/sh", Args: []string{"-c", script}}, Bare())
	if _, err := grouped(cmd, 0, drainWait, Limits{}, nil, false); err != nil {
		t.Fatal(err)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	t.Cleanup(func() {
		endGroup(pgid)
		_ = in.Close()
		_ = cmd.Wait()
	})
	within(t, "the shell's ready line", func() {
		if line, err := bufio.NewReader(out).ReadString('\n'); line != "ready\n" || err != nil {
			t.Errorf("the shell wrote %q (%v), want its ready line", line, err)
		}
	})
	if t.Failed() {
		t.FailNow()
	}
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pgid)
	if err != nil || len(procs) != groupFits+3 {
		t.Fatalf("the two-call listing of the group: %d processes (%v), want the shell and its %d sleeps", len(procs), err, groupFits+2)
	}
	return pgid, kinfoPids(procs)
}

// kinfoPids is the pids of procs, sorted.
func kinfoPids(procs []unix.KinfoProc) []int {
	pids := make([]int, 0, len(procs))
	for i := range procs {
		pids = append(pids, int(procs[i].Proc.P_pid))
	}
	slices.Sort(pids)
	return pids
}
