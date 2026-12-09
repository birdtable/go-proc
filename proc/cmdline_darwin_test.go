package proc

import (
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
