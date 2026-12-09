package proc

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// pastCap is the size of the argv-past-cap helper's argument area: 1 MiB and a page, in arguments of
// 1023 bytes each ended by a NUL, so the area is past Cmdlines' byte cap and far below its count of
// arguments.
const pastCap = 1<<20 + 1<<12

// TestCmdlinesLeavesOutACmdlinePastItsCap: a helper whose argument area, set by
// prctl(PR_SET_MM, PR_SET_MM_MAP) with no capability, is more than 1 MiB is left out of Cmdlines,
// which returns, and holds this process. The helper's cmdline is read first and must be past the
// cap, so a kernel that refuses the call fails the row, saying so, rather than passing it unread.
//
// What it costs when this fails: any process of any user that /proc lets this one read makes
// Cmdlines read all its argument area, however large, into the caller's memory, and split it.
func TestCmdlinesLeavesOutACmdlinePastItsCap(t *testing.T) {
	t.Parallel()
	var size int
	var list []Cmdline
	var listErr error
	res, _, err := onPid(t, helperCmd(t, "argv-past-cap"), func(pid int) error {
		defer endHelper(pid)
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
		if err != nil {
			return fmt.Errorf("the helper's cmdline: %w", err)
		}
		if size = len(b); size <= 1<<20 {
			return fmt.Errorf("the helper's cmdline is %d bytes, not past the cap: the kernel refused PR_SET_MM_MAP", size)
		}
		list, listErr = Cmdlines()
		for i := range list {
			if list[i].Pid == pid {
				return fmt.Errorf("Cmdlines holds the helper %d, %d arguments in %d bytes; want it left out", pid, len(list[i].Argv), size)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("%v; the helper wrote %q", err, res.Stderr)
	}
	if listErr != nil {
		t.Errorf("Cmdlines beside a cmdline past the cap: %v, want the list", listErr)
	}
	if !holds(list, os.Getpid()) {
		t.Errorf("Cmdlines beside a cmdline past the cap holds %d entries, not this process %d", len(list), os.Getpid())
	}
}

// holds is whether list has an entry for pid.
func holds(list []Cmdline, pid int) bool {
	for i := range list {
		if list[i].Pid == pid {
			return true
		}
	}
	return false
}

// TestCmdlinesCapReadsOneBytePastItAndCountsBeforeTheSplit: readUpTo reads a cmdline of cmdlineMax
// bytes whole, and of more to cmdlineMax+1 bytes and no further, however large; argvOf keeps the
// first, leaves out the rest, and keeps argvMax arguments, ended by a NUL or not, and leaves out one
// more.
//
// What it costs when this fails: a process that sets its argument area past the cap has Cmdlines
// read all of it, or split a cmdline of NULs into a list as long as it is, in the caller's memory.
func TestCmdlinesCapReadsOneBytePastItAndCountsBeforeTheSplit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		size, read int
		kept       bool
	}{
		{cmdlineMax, cmdlineMax, true},
		{cmdlineMax + 1, cmdlineMax + 1, false},
		{8 * cmdlineMax, cmdlineMax + 1, false},
	} {
		src := bytes.Repeat([]byte(strings.Repeat("a", 1023)+"\x00"), c.size/1024+1)[:c.size]
		r := bytes.NewReader(src)
		b, err := readUpTo(r, cmdlineMax)
		if err != nil || len(b) != c.read || len(src)-r.Len() != c.read {
			t.Errorf("readUpTo of %d bytes: %d bytes, %d read of the source, %v; want %d, %d, nil", c.size, len(b), len(src)-r.Len(), err, c.read, c.read)
		}
		if argv, ok := argvOf(b); ok != c.kept || ok && len(argv) != c.size/1024 {
			t.Errorf("argvOf of %d bytes: %d arguments, %t; want %d, %t", len(b), len(argv), ok, c.size/1024, c.kept)
		}
	}
	for _, c := range []struct {
		line string
		n    int
		kept bool
	}{
		{strings.Repeat("\x00", argvMax), argvMax, true},
		{strings.Repeat("\x00", argvMax+1), 0, false},
		{"x" + strings.Repeat("\x00x", argvMax-1), argvMax, true},
		{"x" + strings.Repeat("\x00x", argvMax), 0, false},
	} {
		if argv, ok := argvOf([]byte(c.line)); ok != c.kept || len(argv) != c.n {
			t.Errorf("argvOf of %d bytes: %d arguments, %t; want %d, %t", len(c.line), len(argv), ok, c.n, c.kept)
		}
	}
	if argv, ok := argvOf(nil); ok || argv != nil {
		t.Errorf("argvOf of no bytes: %q, %t; want none, false", argv, ok)
	}
}
