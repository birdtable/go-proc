package proc

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// ErrCmdlinesBudget is Cmdlines' error where what its listing holds passed its budget, 64 MiB
// counted as each argument's bytes and 16 for its header: the entries returned with it are
// partial.
var ErrCmdlinesBudget = errors.New(
	"proc: the listing passed its budget; the entries returned are partial")

// ErrCmdlinesUnread is what a CmdlinesUnreadError matches by errors.Is: a process whose command line
// Cmdlines did not read in time is in none of the entries returned with it, so its absence there
// says nothing of it.
var ErrCmdlinesUnread = errors.New(
	"proc: a process's command line was not read in time; the entries returned leave it out unread")

// CmdlinesUnreadError is Cmdlines' and CmdlinesContext's error where the listing left a process
// unread: its read had not ended within its second, or by CmdlinesContext's deadline or its cancel; a
// read of it that an earlier listing left, or that began more than a second before, still ran; or 64
// reads ran, and where CmdlinesContext has a deadline, still ran at it. It matches ErrCmdlinesUnread
// by errors.Is, and where CmdlinesContext's context ended the listing, the error it comes in also
// matches that context's error. The entries returned with it are each process read, and a process of
// Pids, unread, is unknown, not absent: it may run, with any arguments.
type CmdlinesUnreadError struct {
	// Pids is each unread process's pid, in order of pid.
	Pids []int
}

// unreadNamed is the most pids Error names: past it, it counts the rest.
const unreadNamed = 16

// Error names the unread pids, the first 16 and a count of the rest.
func (e *CmdlinesUnreadError) Error() string {
	var b strings.Builder
	b.WriteString("proc: the command line of each of these processes was not read in time, so whether each runs is unknown, not absent: pid")
	for i, pid := range e.Pids {
		if i == unreadNamed {
			b.WriteString(" and " + strconv.Itoa(len(e.Pids)-i) + " more")
			break
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(" " + strconv.Itoa(pid))
	}
	return b.String()
}

// errCmdlinesUnread is ErrCmdlinesUnread as it was given here, so a value stored in it later never
// changes what a CmdlinesUnreadError matches.
var errCmdlinesUnread = ErrCmdlinesUnread

// Is is whether target is ErrCmdlinesUnread, the value it was given at init.
func (e *CmdlinesUnreadError) Is(target error) bool { return target == errCmdlinesUnread }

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
// A read of a process's command line can be slow, and none can be ended once begun: on macOS the
// kern.procargs2 sysctl pages the process's arguments back in, and on Linux a read of another
// process's command line reads that process's memory, and blocks for as long as that process stalls
// the page, as one does that registers its argument area with userfaultfd, on a kernel before 5.11
// or from 5.11 on where vm.unprivileged_userfaultfd is 1, or maps it from a FUSE file system, on a
// kernel before 4.17. So each process is read in a goroutine Cmdlines can leave, and waited on for a
// second (cmdlineReadBound): past it, the process is unread, and the listing goes on to the next
// pid. A stalled process holds Cmdlines a second at most, and each stalled one a second more, read in
// order of pid. The read left runs on, holding its own descriptor of the proc mount on Linux and its
// own handle of the process on Windows, and what it gives is dropped. While it runs, a process is
// unread at once in a Cmdlines listing, with no second read of it begun. Reads are capped at 64
// (cmdlineReadsMax), in every listing together, CmdlinesContext's included, and the cap counts each
// read running: where 64 run and all 64 are stalled, a process is unread at once; where any of them
// is still waited on, within its second, or until the deadline for a read CmdlinesContext began
// under one, the process's read begins past the cap. A stalled read is left by every listing, or
// past its second with no deadline listing waiting on it that began it under one. So at most 64
// reads begun under a deadline run at once, and fewer than 64 more, left past their second, and one
// for each Cmdlines listing in flight, begun by Cmdlines. A listing that meets a read of a process another listing began, still in its second and still waited
// on, waits on that read to the same end and takes what it gives. That read began before this
// listing's list of pids, so on Linux and macOS, where a pid can be used again within the second, the
// joined pid's new process takes the old one's result: its arguments, or left out as the old one was,
// not named unread. On Windows the read's handle keeps the old pid from being used again.
//
// The listing holds at most 64 MiB in all (cmdlinesBudget), counted as each argument's bytes and
// 16 for its header, which an ordinary system is far under. The budget is counted in order of pid,
// whatever order the reads end in, and past it the listing ends: Cmdlines returns the entries of the
// lowest pids, up to the budget, with ErrCmdlinesBudget, and a pid past it is neither kept nor named
// unread. An unread process costs nothing. The bound is on the whole listing because one user's forked
// children share their parent's argument area, so each costs that user a process and no memory.
// A caller given ErrCmdlinesBudget can't read a process's absence from that partial list as its
// end: a process past the budget was never read, so what the list leaves out is unknown, not gone.
//
// The error is the listing's, ErrCmdlinesBudget, a *CmdlinesUnreadError naming each process left
// unread, or both of the last two joined, where the listing left a process unread below the pid the
// budget ended it at. With either, the entries returned are each process read, and what the list leaves out
// is unknown, not absent. On a system Table does not read, it is an error that wraps
// errors.ErrUnsupported.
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
	return CmdlinesContext(context.Background()) //nolint:forbidigo // go.concurrency.1: Cmdlines takes no context, and reads as it did before CmdlinesContext, with one that never ends
}

// CmdlinesContext is Cmdlines, its listing bounded by ctx. Where ctx has no deadline, it reads as
// Cmdlines does, one process after another, each for a second. Where it has one, each process's read
// is begun in order of pid, none waiting on another's end, and each is waited on until that deadline,
// which may be past Cmdlines' second: a process that finds 64 reads running waits for one to end,
// until the deadline, so the deadline bounds the whole listing, every read running stalled for good
// included. Either way, a listing joins a read of a process another listing began only while that
// listing still waits on it and within its first second, and takes what it gives: a read every
// listing waiting on it has left gives what it reads to none. A listing that meets a read it can't
// join, left or past its second, names its process unread with no second read of it begun where ctx
// has no deadline, as Cmdlines does; where ctx has one, it waits for that read to end, until the
// deadline, takes nothing from it, and then reads the process itself. When ctx ends, by its deadline or a cancel, the listing
// returns at once: each entry read, in order of pid, and a *CmdlinesUnreadError naming each process
// not read, in an error that also matches ctx's error by errors.Is. A ctx already ended when it is
// called begins no read, and is nil and ctx's error. A ctx that ends once every process was read
// changes nothing. The budget, ErrCmdlinesBudget and each other part of the result are Cmdlines'. On
// a system Table does not read, it is an error that wraps errors.ErrUnsupported, as Cmdlines is.
func CmdlinesContext(ctx context.Context) ([]Cmdline, error) {
	if !tableHere {
		return nil, errNoTable
	}
	if err := ctx.Err(); err != nil {
		return nil, err //nolint:wrapcheck // the caller's own ctx error, as an ended ctx gives it
	}
	list, err := cmdlines(ctx)
	slices.SortFunc(list, func(a, b Cmdline) int { return cmp.Compare(a.Pid, b.Pid) })
	return list, err
}
