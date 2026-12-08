package proc

import (
	"cmp"
	"slices"
)

// Cmdline is one process's command line: its pid, and the arguments it holds, the first the name it
// was started by.
type Cmdline struct {
	Pid  int
	Argv []string
}

// Cmdlines is the command line of every process of the system whose command line this one can read,
// one entry for each, in order of pid, from one listing of the processes. A process is left out, and
// fails nothing, where its command line can't be read:
//   - this process is refused it, as for another user's process to a caller not root on macOS, a
//     protected or another user's process on Windows, or one /proc's hidepid hides on Linux;
//   - it ends between the listing and the read;
//   - it holds no command line, as a kernel thread and a zombie do on Linux, and a zombie on macOS;
//   - or what the system gives is not a command line that splits, which none does but by a fault.
//
// The error is the listing's alone. On a system Table does not read, it is an error that wraps
// errors.ErrUnsupported.
//
// Argv is what the process holds now, read from it, which a process may change: on each system a
// program can write over its own arguments, so Argv says what a process claims, not what started it.
// Unlike Table, Cmdlines reads arguments, which can hold a secret a program was handed, as a token on
// its command line: a caller keeps Argv as it would that secret.
//
// macOS reads the kern.procargs2 sysctl; Linux each /proc/<pid>/cmdline below the mount procOwn
// checks, split at each NUL; Windows each process's command line by NtQueryInformationProcess,
// opened for limited query alone, split as CommandLineToArgvW splits it.
func Cmdlines() ([]Cmdline, error) {
	if !tableHere {
		return nil, errNoTable
	}
	list, err := cmdlines()
	slices.SortFunc(list, func(a, b Cmdline) int { return cmp.Compare(a.Pid, b.Pid) })
	return list, err
}
