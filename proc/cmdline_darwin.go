package proc

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: a process's arguments are read by the kern.procargs2 sysctl, by its MIB, in x/sys alone
)

// cmdlines is Cmdlines: the processes of one kern.proc.all sysctl (processTable), each read by
// argvOf through cmdlineReads until ctx ends. pid 0, the kernel's, is no process here.
func cmdlines(ctx context.Context) ([]Cmdline, error) {
	tab, err := processTable(procRoot{})
	if err != nil {
		return nil, fmt.Errorf("proc: listing the processes: %w", err)
	}
	pids := make([]int, 0, len(tab))
	for pid := range tab {
		if pid > 0 {
			pids = append(pids, pid)
		}
	}
	return listCmdlines(ctx, cmdlineReads, pids, func(pid int) func() ([]string, bool) {
		return func() ([]string, bool) { return argvOf(pid) }
	})
}

// argvOf is pid's arguments by the kern.procargs2 sysctl, read by readTwice, and whether they were
// read: none where the sysctl is refused, as for another user's process to a caller not root, or the
// process is gone or a zombie.
func argvOf(pid int) ([]string, bool) {
	return readTwice(func() ([]byte, error) { return unix.SysctlRaw("kern.procargs2", pid) })
}

// readTwice is the arguments procargs finds in what read gives, read twice and kept only where both
// reads give the same bytes: the kernel copies the process's memory as it stands, so a process that
// writes over its arguments while they are read could give a buffer of two states, or a tail its own
// text shapes. A read that fails is no arguments.
func readTwice(read func() ([]byte, error)) ([]string, bool) {
	b, err := read()
	if err != nil {
		return nil, false
	}
	again, err := read()
	if err != nil || !bytes.Equal(b, again) {
		return nil, false
	}
	return procargs(b)
}

// procargs is the arguments kern.procargs2 gives in b, and whether b holds them: a 32-bit argc, the
// path the process execs ended by a NUL, the NULs that pad it, then argc strings each ended by a NUL,
// and the environment after them, which is not read. An empty argv[0] can't be told from the
// padding, as ps can't tell it: it is skipped, and argc strings are read from the next on. b that
// holds fewer than argc strings, or an argc below 1, is no arguments.
func procargs(b []byte) ([]string, bool) {
	if len(b) < 4 {
		return nil, false
	}
	argc := int(int32(binary.NativeEndian.Uint32(b))) //nolint:gosec // G115: argc is the kernel's int, read as one
	path, rest, ok := bytes.Cut(b[4:], []byte{0})
	if !ok || len(path) == 0 || argc < 1 || argc > len(rest) {
		return nil, false
	}
	rest = bytes.TrimLeft(rest, "\x00")
	argv := make([]string, 0, argc)
	for range argc {
		var arg []byte
		if arg, rest, ok = bytes.Cut(rest, []byte{0}); !ok {
			return nil, false
		}
		argv = append(argv, string(arg))
	}
	return argv, true
}
