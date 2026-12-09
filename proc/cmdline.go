package proc

import (
	"cmp"
	"errors"
	"slices"
)

// ErrCmdlinesBudget is Cmdlines' error where what its listing holds passed its budget, 64 MiB
// counted as each argument's bytes and 16 for its header: the entries returned with it are
// partial.
var ErrCmdlinesBudget = errors.New(
	"proc: the listing passed its budget; the entries returned are partial")

// Cmdline is one process's command line: its pid, and the arguments it holds, the first the name
// it was started by.
type Cmdline struct {
	Pid  int
	Argv []string
}

// Cmdlines is the command line of every process of the system whose command line this one can
// read, one entry for each, in order of pid, from one listing of the processes. A process is left
// out, and fails nothing, where its command line can't be read:
//   - this process is refused it, as for another user's process to a caller not root on macOS, a
//     protected or another user's process on Windows, or one /proc's hidepid hides on Linux;
//   - it ends between the listing and the read;
//   - it holds no command line, as a kernel thread and a zombie do on Linux, and a zombie on
//     macOS;
//   - what the system gives is not a command line that splits, which none does but by a fault, or
//     on Windows a UNICODE_STRING whose lengths or text do not lie within what the query wrote;
//   - it is past Cmdlines' bounds: on Linux, a cmdline of more than 1 MiB (cmdlineMax), of which
//     no more than a byte past it is read, or of more than 65,536 arguments (argvMax), counted
//     before the split. Exec allows 2 MiB of arguments at the usual 8 MiB stack limit, so a
//     process started with 1 to 2 MiB of them, as a shell's glob over a large folder gives, is an
//     ordinary one, and is left out too; and a program sets its argument area to any size by
//     prctl(PR_SET_MM_MAP);
//   - or it changed while read: on macOS kern.procargs2 is read twice, and kept only where both
//     reads give the same bytes.
//
// On Linux a read of another process's command line reads that process's memory, and blocks for
// as long as that process stalls the page: one that registers its argument area with userfaultfd,
// on a kernel before 5.11 or from 5.11 on where vm.unprivileged_userfaultfd is 1, or maps it from
// a FUSE file system, on a kernel before 4.17, holds Cmdlines for as long as it likes. No bound on
// that is built: a caller that can't wait reads in a goroutine it can leave.
//
// The listing holds at most 64 MiB in all (cmdlinesBudget), counted as each argument's bytes and
// 16 for its header, which an ordinary system is far under. Processes are read in order of pid,
// and past the budget the listing ends: Cmdlines returns the entries read before it, the lowest
// pids, with ErrCmdlinesBudget. The bound is on the whole listing because one user's forked
// children share their parent's argument area, so each costs that user a process and no memory.
// A caller given ErrCmdlinesBudget can't read a process's absence from that partial list as its
// end: a process past the budget was never read, so what the list leaves out is unknown, not gone.
//
// The error is the listing's, or ErrCmdlinesBudget. On a system Table does not read, it is an
// error that wraps errors.ErrUnsupported.
//
// Argv is what the process holds now, read from it, which a process may change: on each system a
// program can write over its own arguments, so Argv says what a process claims, not what started
// it. Unlike Table, Cmdlines reads arguments, which can hold a secret a program was handed, as a
// token on its command line: a caller keeps Argv as it would that secret.
//
// macOS reads the kern.procargs2 sysctl; Linux each /proc/<pid>/cmdline below the mount procOwn
// checks, read to 1 MiB and a byte, split at each NUL; Windows each process's command line by
// NtQueryInformationProcess, opened for limited query alone, split as CommandLineToArgvW splits
// it.
func Cmdlines() ([]Cmdline, error) {
	if !tableHere {
		return nil, errNoTable
	}
	list, err := cmdlines()
	slices.SortFunc(list, func(a, b Cmdline) int { return cmp.Compare(a.Pid, b.Pid) })
	return list, err
}
