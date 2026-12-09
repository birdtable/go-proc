package proc

import (
	"errors"
	"os"
	"slices"
	"testing"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the row reads this process's own kern.procargs2, by its MIB, in x/sys alone
)

// TestProcargsOfATailOfARealReadIsNotItsArguments: procargs of this process's own kern.procargs2 is
// os.Args, and of each tail of that read, its last n bytes for every n shorter than it, is never
// os.Args, as a read of a process that wrote over its arguments while they were copied could be cut.
//
// What it costs when this fails: a buffer the kernel copied partway, or one whose start a process
// shaped by its own arguments, is taken as a command line it does not hold.
func TestProcargsOfATailOfARealReadIsNotItsArguments(t *testing.T) {
	t.Parallel()
	b, err := unix.SysctlRaw("kern.procargs2", os.Getpid())
	if err != nil {
		t.Fatalf("kern.procargs2 of this process: %v", err)
	}
	if argv, ok := procargs(b); !ok || !slices.Equal(argv, os.Args) {
		t.Fatalf("procargs of this process's %d bytes: %q, %t; want %q", len(b), argv, ok, os.Args)
	}
	for n := 1; n < len(b); n++ {
		if argv, ok := procargs(b[len(b)-n:]); ok && slices.Equal(argv, os.Args) {
			t.Errorf("procargs of the last %d of %d bytes: %q, this process's arguments; want them not", n, len(b), argv)
		}
	}
}

// TestReadTwiceLeavesOutTwoReadsThatDiffer: readTwice of two reads of this process's own
// kern.procargs2 that give the same bytes is os.Args; of two that differ, the second with its last
// byte changed or cut short, it is no arguments, as is a read that fails, first or second.
//
// What it costs when this fails: a process that writes over its arguments while the kernel copies
// them has a buffer of two states, or one it shaped, taken as the command line it holds.
func TestReadTwiceLeavesOutTwoReadsThatDiffer(t *testing.T) {
	t.Parallel()
	b, err := unix.SysctlRaw("kern.procargs2", os.Getpid())
	if err != nil {
		t.Fatalf("kern.procargs2 of this process: %v", err)
	}
	reads := func(second []byte, errs ...error) func() ([]byte, error) {
		n := 0
		return func() ([]byte, error) {
			n++
			if n <= len(errs) && errs[n-1] != nil {
				return nil, errs[n-1]
			}
			if n == 1 {
				return b, nil
			}
			return second, nil
		}
	}
	if argv, ok := readTwice(reads(slices.Clone(b))); !ok || !slices.Equal(argv, os.Args) {
		t.Errorf("readTwice of two equal reads: %q, %t; want %q", argv, ok, os.Args)
	}
	changed := slices.Clone(b)
	changed[len(changed)-1] ^= 1
	refused := errors.New("refused")
	for name, read := range map[string]func() ([]byte, error){
		"the second with its last byte changed": reads(changed),
		"the second cut a byte short":           reads(b[:len(b)-1]),
		"a first read that fails":               reads(b, refused),
		"a second read that fails":              reads(b, nil, refused),
	} {
		if argv, ok := readTwice(read); ok {
			t.Errorf("readTwice of %s: %q, true; want no arguments", name, argv)
		}
	}
}
