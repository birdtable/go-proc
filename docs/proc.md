# proc: what it does beyond Run, and what each system holds

The reference for [`proc`](../proc). The package doc on
[pkg.go.dev](https://pkg.go.dev/github.com/birdtable/go-proc/proc) says exactly what each bound holds.

## A few more things `proc` does

- **Limits.** `Limits.TreeMemory` caps the memory of the whole tree, on Linux (in a cgroup systemd
  delegated) and on Windows. `Limits.Contained` also keeps a Linux tree from leaving that limit.
- **Peak memory.** `Cmd.ReadPeak` reports the most memory the run held.
- **Detached trees.** `proc.Start` starts a program in a tree that outlives the caller, unless you
  ask otherwise, and `proc.Interrupt` and `proc.Stop` ask it to stop and end it from any process. It
  starts at the caller's own priority; `Detached.Priority` of `PriorityReset` starts it at the
  system's ordinary one from a caller that runs low, on Windows, where it is refused if a job around
  the caller holds its processes to another priority class, and on Linux and macOS, where a process
  may not lower its own nice, is refused from any nice but 0, so nothing starts at a priority you did
  not ask for.
- **A tree that leaves the job it is started in, on Windows.** There a tree `Start` makes from inside
  a job, as a program under `Run` or in another `Start` tree is, ends with that job. To outlive it,
  both sides ask: the run sets `Cmd.AllowBreakaway`, the outer tree `Detached.AllowBreakaway`, or the
  `Foreground` run `Fore.AllowBreakaway`, and the program inside starts its tree with
  `Detached.Breakaway`. Every job around the caller has to let the tree go: a run inside a `Start` tree
  needs both set, and a `JoinTree` one never does. Where any does not, `Start` starts nothing and the
  error matches `proc.ErrNoBreakaway`, never a tree that is still held. What it costs: any program of a
  run or a tree that allows it can leave by asking, not only one go-proc starts. One that left a run
  outlives it, its timeout and your program, so a run with it and any `Limits` is refused;
  `Cmd.Priority` goes with it. One that left a tree is not reached by `Stop` or `Interrupt`, nor counted
  by `Usage` or `Pids`. One that left a `Foreground` run outlives it only once its parent no longer runs
  in the run's tree, so start it from a program that then exits. On Linux and macOS these fields change
  nothing: there a run's kill reaches the processes descended from its program, so a tree started inside
  a run may end with it.
- **A tree that leaves the systemd unit it is started in, on Linux.** Stopping or restarting a unit
  ends every process in it, a tree `Start` made among them. `Detached.LeaveUnit` starts the tree in
  a scope of its own under the user's systemd manager instead, so it outlives the unit. It runs `/usr/bin/systemd-run`, or `/bin/systemd-run` where that isn't there, and never one from `PATH`; on a system that keeps it elsewhere, as NixOS does, `Detached.LeaveUnitBy` takes its absolute path instead.
  `Start` returns once the program is in that scope, or within 30 seconds starts nothing and the error
  matches `proc.ErrNoLeaveUnit`, as where no `systemd-run` is found, never a tree that is still in
  the unit. The program gets the arguments, environment, folder and open files a plain start gives,
  but for a descriptor from 3 to 6 that your process itself leaves open to its children, as one a
  socket unit hands it: that one is closed in the program. Its path, arguments and environment are
  on no command line of `systemd-run`'s and not in the scope's name. The manager is found by your
  process's `XDG_RUNTIME_DIR` or `DBUS_SESSION_BUS_ADDRESS`, which a system service has only if its unit sets one. It ends after
  the account's last logout, and the scope with it, unless lingering is on (`loginctl
  enable-linger`). A tree that leaves the unit leaves the cgroup of the run it was started in too,
  so that run's `Limits` no longer hold it. Refused on Linux: `EndWithParent` beside either field, both fields at once, a path that
  is not absolute, a caller whose binary is setuid or has file capabilities, and a system with
  cgroup v1 alone. Where systemd is not the init, and on every other system, it changes nothing. CI
  runs it on ubuntu-latest and prints the version of systemd there; the behaviour it is built on was
  first seen on systemd 259, and older versions were not run.
- **Ending a whole tree.** `proc.EndTree` ends a program you started and every process it started,
  across process groups and sessions, and `proc.EndTreeID` does the same for a detached tree by its id.
  On Windows both wait until each process has ended, not only until its exit code is set, and one that
  outlasts the wait is in `TreeEnd.Alive`. On Linux and macOS a process known to be of the tree whose
  state can't be read, as when your process has no file descriptor left, isn't taken for one that has
  ended: it's sent nothing until it can be read, and one that never can be is in `TreeEnd.Alive`, with
  the read's error.
  On Linux, where the first read of the system's processes misses one that way, both refuse with that
  error and nothing was signalled.
- **Ending with your process.** `Cmd.EndWithParent` ends a run's whole tree when your process dies
  while the run is going, by SIGKILL too, which no deferred call or handler of yours sees. On Linux
  and macOS a `/bin/sh` reaper, in a process group of its own, kills the run's group once the pipe
  your process holds closes; on Linux the program also gets its parent death signal. On Windows every
  run's job already ends with your process. A process that left the group, by `setsid` or `setpgid`,
  is not reached on Linux and macOS, nor is one the reaper may not signal, such as a program that
  changed its user. On macOS a process forked as a kill lands escapes that kill, so the reaper kills
  again while the system says the group is there, up to 600 times, which take 5 seconds at least. At
  the user's process limit it may end sooner. What outlives its kills runs on, with nobody told. On
  both systems an exec closes the pipe too, so if your process replaces itself by exec while the run
  is going, the run's group ends, though your pid lives on.
- **A detached tree that ends with your process.** `Detached.EndWithParent` does the same for a tree
  `Start` makes, which without it outlives you. On Linux and macOS the same reaper holds it, in a session
  of its own, and on Windows a job your process keeps open. It holds until `Leader.Wait` reaps the
  leader, which ends nothing: what the leader left runs on, and outlives you. Releasing or dropping the
  `Leader` doesn't let go. With `Breakaway` the tree leaves your jobs and still ends with you. On Linux
  and macOS a process that left the leader's group is not reached: each `Run` inside the tree makes a
  group of its own, so that run sets `Cmd.EndWithParent` too. Nor is a tree whose starter dies between
  the leader's start and the reaper's reading of its group. Call `Wait` even where something else reaps
  the leader, as an ignored SIGCHLD does, so the reaper lets go of the group's id. On Linux and
  macOS the tree also ends if your process replaces itself by exec, though your pid lives on, and
  after `Leader.Release` a leader that has exited stays a zombie until your process ends.
- **Running in the foreground.** `proc.Foreground` runs a program with your own stdin, stdout and
  stderr, in a tree of its own that `Stop` and `EndTreeID` reach by the id it hands you, passes it the
  signals you name, and once it exits ends what it left behind: one SIGTERM and up to a minute
  (`DefaultLeft`), or the wait you set, or at once. On Unix the tree is not the terminal's foreground
  group, so a nil `Forward` passes it SIGINT, SIGQUIT, SIGHUP and SIGTERM, less any your process
  ignores (as under `nohup`), and the terminal's Ctrl+C or a hangup ends the tree with this process;
  an empty `Forward` passes it none. Where your process ignores SIGCHLD, a program that exits before its
  tree is named, here or in `Start`, is an error and nothing is signalled, as its pid may be another's by
  then: what it had started runs on. Nor is a signal passed on to a program that has been reaped so.
- **Stopping on Ctrl+C.** `proc.StopContext(parent)` gives a context that ends when your process is
  asked to stop: on Unix by SIGINT, SIGTERM or SIGHUP, the signals a nil `Forward` passes on less
  SIGQUIT; on Windows by Ctrl+C, Ctrl+Break, or the console's close, logoff and shutdown events. A
  signal your process ignores stays ignored. Call its stop once the context ends, as with
  `signal.NotifyContext`, so a second Ctrl+C ends the process.
- **Running elevated.** `proc.Elevated()` tells you whether your process runs with the system's full
  rights: as root (an effective user id of 0) on Unix, and with a token Windows reads as elevated on
  Windows. On Windows that is not whether the account is in Administrators: a member whose token UAC
  split is not elevated, and a Backup Operator's or a service account's token is.
- **Files only your user can write.** `proc.NarrowUmask()` adds 022 to your process's umask on Unix, so
  that group and others can't write the files and folders it makes from then on, nor those of any child
  started after it. It only takes rights: a stricter mask, as 077, stays. Call it once, first thing in
  `main`: to read the mask it sets 0777 for a moment, and a file another goroutine makes in that
  moment has no rights at all, for your user neither. A child started in that moment waits. It covers no
  file that was there before, none whose mode a chmod sets, and none made in a folder whose ACL hands a
  write right down, which gets past the umask on Linux and on macOS. It makes nothing private: group and
  others can still read what the old mask let them read. On Windows it does nothing.
  `proc.NarrowUmaskBy(0o077)` takes the rights you name instead, here every right of group and others, so
  what is made after it is your user's alone. It too only ever takes rights. A mask of 0, or one with a
  bit outside 0777, is refused, and on Windows it gives an error matching `errors.ErrUnsupported`.
- **Becoming another program.** `proc.Replace(path, args, environ)` makes your process the program at
  `path`, the exec of Unix: the same pid, no child, and no return unless it failed. `path` is absolute,
  and `proc.OnPath` finds one by its name. A nil `environ` is `proc.Bare()`, not your process's own. No
  deferred call runs, so flush and close first. The program keeps your process's umask, folder, session,
  ignored signals and children, and every descriptor not marked to close at exec. On macOS stop accepting
  connections and receiving descriptors first: Go marks those just after it has them, so one that comes
  at the moment of the exec can reach the program. A run that started your process goes on holding it.
  To give a program a narrower umask than your own, start a process that calls `NarrowUmaskBy` and then
  `Replace`. A `Replace` that fails returns and your process goes on; the error matches
  `proc.ErrNotStarted` where the program is missing or is none. On Windows it is always refused,
  matching `proc.ErrNotHeld` and `errors.ErrUnsupported`: no child is started in its place.
- **Asking first.** `proc.Holds(cmd)` tells you whether this system would refuse a `Cmd`, without
  starting anything.
- **Your own children.** `proc.SelfAndChildren()` gives your process and each of its direct children,
  by pid, each as `proc.Table` gives it: parent, group, start, name, resident memory and CPU time. No
  grandchild is in it. The parent is the one the system names at that moment: on macOS a child that a
  debugger has attached to is the debugger's, and on Linux a process that takes in orphans, as pid 1 of
  a container does, has them as its children. On macOS `Table` can take over a second on a loaded
  machine, most likely as its list waits for processes that are in the middle of an exec;
  `SelfAndChildren` never asks for that list. There a child that runs as another user, such as `sudo`,
  can still make it wait while that child is in an exec, and in a sandbox that denies the list of pids
  it is an error matching `os.ErrPermission`. On Linux it reads every process's `stat`, as `Table`
  does, and where `/proc` is mounted with `hidepid` a child that runs as another user is left out, with
  no error, unless you are root. On Windows it opens your process and its children alone, and leaves
  out a child whose parent or start Windows won't say. A clock set back there can leave out a child
  too. Where `Table` is not read, it is refused with `errors.ErrUnsupported`.
- **Command lines.** `proc.Cmdlines` lists every process whose command line you can read, by pid,
  with its arguments split as the program got them: one with a space stays one, and an empty one is
  kept. A process you are refused, one that ends while the list is read, and one with no command line
  (a kernel thread or a zombie) are left out, never an error. The arguments are what the process
  holds now, which it can write over, so they say what a process claims, not what started it; and
  they can hold a secret a program was handed, which `proc.Table` never reads.
  Past a budget of 64 MiB for the whole list, it returns the lowest pids it read with an error
  matching `proc.ErrCmdlinesBudget`: a process that list leaves out is unknown, not gone.
  The budget is counted in pid order whatever order the reads end in, and the list never holds past it.
  Each process's read is waited on for a second at most, one after another. Reads are capped at 64
  across every list: a pid that finds 64 running, all of them stalled (left, or past their second
  with no deadline list waiting on a read it began), is unread at once, and one that finds any of
  them still waited on, within its second or until a deadline list's deadline, begins its read past
  the cap. A process unread is left
  out, and the rest are returned with a `*proc.CmdlinesUnreadError` naming each unread pid, which
  matches `proc.ErrCmdlinesUnread`. An unread process is unknown too, not gone.
  `proc.CmdlinesContext(ctx)` with no deadline reads the same way. With a deadline, its reads begin
  in pid order, none waiting on another, each waited on until the deadline, and a pid that finds 64
  running waits for one to end, until the deadline; the deadline bounds the whole list. When `ctx`
  ends, the list returns at once, its error matching `ctx.Err()` too, and a `ctx` already ended
  begins no read: no list and `ctx.Err()`. A read that every list waiting on it has left runs on and
  gives its result to no list. While it runs, or while a read is past its second, that process is
  unread at once in a list with no deadline; a list with one waits for that read to end, until its
  deadline, takes nothing from it, and then reads the process itself. A list
  that meets another list's read still in its second, and still waited on, takes what that read
  gives, and that read began before this list's pids: on Linux and macOS, where a pid can be used
  again meanwhile, a new process at that pid takes the old one's result, its arguments or left out
  as the old one was, not named unread. On Windows the read's handle keeps the pid from being used
  again.
- **A program on a PATH you give.** `proc.OnPath(name, path)` says whether another process, given that
  `PATH`, would find a program, without reading your process's own and without starting anything.
  `PathHit.Program` is the file the system starts itself. `PathHit.Script`, on Windows alone, is a file
  that starts with `#!`, which only a shell runs. Empty and relative entries are skipped, where a Unix
  shell would look in its current folder, and `PATHEXT` is not read, so no `.bat` or `.cmd` file is
  found.
- **A program's file name, both ways.** `proc.FileName(goos, id)` is the file name a program has on a
  system, and `proc.ProgramName(goos, name)` the program a file name or a path means there, so
  `TOOL.EXE` is `tool` on Windows and itself elsewhere. `LocalFileName` and `LocalProgramName` ask for
  the system your process runs on. `proc.CommandName(goos, name)` is for a gate that refuses by a name:
  on Windows it takes off one `.exe`, `.cmd`, `.bat` or `.com`, so `npm` and `npm.cmd` are both `npm`.
  `proc.CommandNames(name)` is for a gate that can't tell which system a name is of, as under WSL: it
  gives each command the name can mean on any system, and the gate refuses if any of them is one it
  refuses, each written in lower case and without the four endings. `/mnt/c/x/NPM.CMD` is `NPM.CMD`
  and `npm`, `tool.exe::$DATA` gives `tool` too, `C:\x\npm.cmd\.` gives `npm`, and a letter a Mac's
  usual disk takes for plain ones, as the long s, is read both ways. No name at all means no command,
  not that it is allowed, and a link, a copy, a Windows short name, a letter an HFS+ disk leaves out,
  as U+200C, quotes and a command inside a shell's line are not seen.
- **Which thread wakes.** On Linux, `proc.ThreadsOf(pid)` gives each living thread of a process with
  its id, its name, its start and its own context switches, where `proc.SwitchesOf` gives the
  process's sum. Read it twice over a window and match the rows by `ID` and `Born` together, as an id
  is used again: the thread whose `Voluntary` rose is the one that waits and wakes. A row only in the
  second read is a thread that started in the window, and a thread that started and ended between the
  reads is in neither. The program sets a thread's name, to any bytes, so quote it to print it. After
  a thread other than the first calls exec, the first thread's counts are not comparable with those
  before it. A `/proc` mounted with `subset=pid` is an error, and every system but Linux is an error
  that matches `errors.ErrUnsupported`.
- **Watching for exits.** `proc.WatchExits(ctx)` gives a watcher you hand pids to, and it sends one
  `proc.Exit` for each watched process when that process exits, not only your own children, with
  no loop that reads the process list: kqueue on macOS, a pidfd for each process on Linux, and a
  process handle on Windows. A pid no process has is reported at once with `proc.ErrNoProcess`,
  and a process that has exited and not been reaped with no error (on Windows, with
  `proc.ErrNoProcess`, as `StartOf` reads it). The start each process had when it was added is
  read before the watch and after it, and `Exit.Born` holds it: a pid that another process has
  taken by then, or that `AddBorn` is given with another start, is reported with
  `proc.ErrReused`, never as an exit. A thread's id on Linux, a pid that answers a kill but whose
  start macOS still does not read once its exec is through, and `AddBorn` of the zero `Born` are
  refused as errors. On Linux, below a `/proc` mounted with `hidepid`, another user's process, or
  one whose stat is refused, is reported with `proc.ErrNoProcess`, as `Table` leaves it out. The
  watch ends with `ctx`.

`proc` is a guard against accidents, not a jail. On Unix, `Run`'s kill (its `Timeout`, its context's
end) reaches every process descended from its program, across process groups and sessions, as read
when the kill fires, and so do `EndTree` and `EndTreeID` as read when they are called; `Stop` reaches
the tree's process group alone. On macOS a process in the middle of an exec is for a moment in no listing
and reached by no kill: `Run` and `Stop` look again for one a listing held before, and one that none held
can run on, with no error. Where your process ignores SIGCHLD, or reaps the program itself, and
only there, the program's pid may be another process's once it has exited, so on Linux and macOS `Run`
asks before each signal by that number, but for a last kill of a program still running once `Grace` and
`Drain` are over, and sends none once the program is no longer its child: what the program had started
then runs on, unless the kill had read it or the run's cgroup on Linux holds it, and `Result.Left` is
true. It's true too where the kill reached a process outside the run's group whose state then can't be
read, but for one that has gone, and `Run`'s error holds the read's. A process that left the tree before that read, by a double fork
whose middle process had already exited, is reparented to init or a subreaper and not reached; on
Linux the run's cgroup, where there is one, still reaches it. On Windows a process that a system service starts on a child's behalf (WMI, Task
Scheduler) is not in the tree, and a process of the tree runs as your user, so it can duplicate the
job's handle: held open, the handle keeps the job, and that process, alive after your program
exits, and lets it allow breakaway, clear kill-on-close or lift the job's limits. With
`Cmd.AllowBreakaway` a process of the tree leaves the job by asking, and is then past the run's kill,
as with `Detached.AllowBreakaway` it is past `Stop`. With `Fore.AllowBreakaway` it outlives the
`Foreground` run, its context's end, the `Left` wait and your program, once its parent no longer runs
in the tree; while its parent runs there, the run's end still ends it, as the tree is read then: one
that leaves between that read and its parent's end runs on. A child is made in its job
before its first instruction, which Windows does only from Windows 10 and Windows Server 2016 on:
an older Windows starts nothing, and says why.
On Linux, a `Limits.Contained` program that skipped the shim, which only an init function of your
own binary can do, can keep your cgroup mount by a descriptor queued in a socket it holds, where the
kernel does not count it: before Linux 5.6, or before 6.1 in a listening socket's unaccepted
connection; or by one registered with an io_uring whose descriptor it registered with the ring and
closed and that it no longer maps (a ring set up in its own memory is one way there); or, where
the kernel has binder, whose binderfs mounts in a user namespace, by one it sent in a binder
transaction not yet read, which holds the file in no descriptor folder and no socket until
the read (`drivers/android/binder.c`, v6.12, lines 2370-2397 and 4611-4640). The check made
when it says ready refuses a socket the kernel counts queued descriptors in, and does not see these.
The refusal includes a socket you hand the run (`Stdin`, `ExtraFiles`): the count cannot say whose the
descriptors are, so hand a descriptor itself rather than queued in a socket you hand, and know that a
local process that can reach a handed listener's or bound datagram socket's address can have the run
refused.
The package docs say exactly what each bound holds.

## Testing a process tree

A test of code that starts, stops or lists processes can do it with no system call of its own, so
with no build tag. These examples use `proc` and
[go-testkit](https://github.com/birdtable/go-testkit) from v0.16.0, and compile on Linux, macOS and
Windows.

### A helper that leads its own tree

The test binary runs itself as the helper, and `HELPER` names the part it plays. The helper's tree
is killed when you ask, and otherwise when the test ends, when its time is up or when the test
process dies.

```go
func TestHelper(t *testing.T) {
	switch part := os.Getenv("HELPER"); part {
	case "":
		t.Skip("runs only as another test's helper")
	case "wait":
		fmt.Println("ready")
		time.Sleep(time.Minute)
	default:
		t.Fatalf("no part %q", part)
	}
}

// startHelper starts TestHelper in that part and gives the first line it wrote.
func startHelper(t *testing.T, part string) (h *testkit.Running, line string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h = testkit.Program(exe).Env("HELPER="+part).StartFor(t, time.Minute, "-test.run=^TestHelper$")
	line, err = bufio.NewReader(h.Stdout()).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return h, strings.TrimSpace(line)
}

func TestAKilledHelper(t *testing.T) {
	h, _ := startHelper(t, "wait")
	if err := h.Kill(); err != nil { // the whole tree, at once
		t.Fatal(err)
	}
	h.Wait()
}
```

On Linux and macOS a process that left the helper's process group, as one in a session of its own
has, is not in that tree: end it by its own tree's id, as below.

### A helper that ignores the request to stop

One more part of `TestHelper`:

```go
case "deaf":
	_, stop := proc.StopContext(context.Background())
	defer stop()
	fmt.Println("ready")
	time.Sleep(time.Minute)
```

Until `stop` is called, the first SIGINT, SIGTERM or SIGHUP ends the context and nothing else, and
each later one does nothing. SIGQUIT and SIGKILL still end the helper, and a program it execs does
not inherit this, as it would an ignored signal. On Windows the same call catches Ctrl+C and
Ctrl+Break, and there is no terminate to ignore.

### A grandchild in a session of its own

One more part, which starts the grandchild with `proc.Start` and writes its tree's id for the test:

```go
case "parent":
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// "wait", never "parent": that one would start another, and so on without end.
	tree, err := proc.Start(proc.Detached{Path: exe, Args: []string{"-test.run=^TestHelper$"},
		Env: append(proc.Bare(), "HELPER=wait")})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println(tree.ID)
	if _, err := tree.Leader.Wait(); err != nil {
		t.Fatal(err)
	}
```

The test ends the tree by the id it read:

```go
_, line := startHelper(t, "parent")
t.Cleanup(func() { _, _ = proc.EndTreeID(proc.TreeID(line), 0) })
```

If the test process dies first, nothing ends the grandchild but its own minute. The id names the
tree only while its leader is there: once the leader has ended and been reaped, `EndTreeID` signals
nothing, and what the leader left runs on. Windows has no such sessions: there the tree is a Job
Object inside the helper's, and ends with it.

### Whether a tree leads a group that is not the test's

```go
func leadsItsOwnGroup(id proc.TreeID) (bool, error) {
	pids, err := proc.Pids(id)
	if err != nil {
		return false, err
	}
	procs, err := proc.Table()
	if err != nil {
		return false, err
	}
	ours := procs[os.Getpid()].Group
	return slices.ContainsFunc(pids, func(pid int) bool {
		return procs[pid].Group == pid && pid != ours
	}), nil
}
```

`Pids` takes only an id that `Start` or `Foreground` gave in this same process. Windows has no
process groups, so this is always false there: ask instead that `pids` does not hold `os.Getpid()`.

### Whether a process has ended

```go
func endsWithin(t *testing.T, pid int, d time.Duration) bool {
	t.Helper()
	w, err := proc.WatchExits(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add(pid); err != nil {
		t.Fatal(err)
	}
	select {
	case _, ok := <-w.Exits():
		if !ok {
			t.Fatal(w.Err())
		}
		return true
	case <-time.After(d):
		return false
	}
}
```

To wait for the end is the sure form: give it a long `d` and require true, which says that the
process has ended, reaped or not. "Still runs" is a guess by time: false says only that no end was
reported within `d`, and on a busy machine a report can come late. A pid that no process has is true
at once, as one that ended and was reaped looks the same as one that never ran: the `Exit`'s `Err`
is `ErrNoProcess` for both. So check first that the pid is one the helper gave, and not 0.

### A request to stop, passed on

Run the code under test in a helper, as one more part of `TestHelper`, `"watch"` here. Send the
request to the helper, never to the test's own process:

```go
h, _ := startHelper(t, "watch")
err := h.Terminate()
if errors.Is(err, errors.ErrUnsupported) {
	t.Skip("this system has no terminate to send")
}
if err != nil {
	t.Fatal(err)
}
if res := h.Wait(); res.Code != 143 { // the code yours exits with
	t.Errorf("exit %d: %s", res.Code, res.Out())
}
```

The helper has to write its line only once the code under test is watching for the signal, or the
signal ends it first. Windows has no terminate to send, so the test is skipped there.

## Systems

Tested, in CI on GitHub's hosted runners, on a pull request once a maintainer asks for the full run:
Linux on amd64 (`ubuntu-latest`), Windows on amd64 (`windows-latest`) and macOS on arm64
(`macos-latest`). Tested daily on main:
those three, and Linux and Windows on arm64 (`ubuntu-24.04-arm`, `windows-11-arm`) and macOS on
amd64 (`macos-26-intel`), whose failure doesn't fail that run. Built, not vetted or tested: Solaris and illumos on amd64,
and AIX on ppc64. FreeBSD and the other Unix systems of the table below are not built in CI. For
v0.24.0, the full release checks (`task release`) ran on Linux, macOS and
Windows at the tagged commit, in CI (`.github/workflows/release-tier.yml`), and with them vet, the
tests with the race detector, and govulncheck. Two of the checks read less there. `namespace`,
which runs proc's tests in a user and pid namespace of their own, has nothing to run on macOS or
Windows, which have no pid namespace. On Linux, proc's `Contained` tests run in a cgroup that
systemd has not delegated, so they prove only the refusal; CI's `contained` job runs them in a
delegated one.

Where a system can't hold what you ask, go-proc refuses with an error, before anything starts, and
never quietly gives you less. What each system refuses, by name:

| System | `proc` | `sandbox` | `service` | `load` | `memory` | `awake` |
|---|---|---|---|---|---|---|
| Linux | `Cmd.Disclaim`; `Limits.Processes`; `Limits.TreeMemory` where no cgroup is delegated to it; `Limits.Contained` to a root caller, without `nsdelegate`, or where its shim can't take a step; `Detached.LeaveUnit` and `LeaveUnitBy` where the tree can't be put in a scope of its own, with `ErrNoLeaveUnit`, and beside `EndWithParent` or each other, and a `LeaveUnitBy` not absolute; `JoinTree`; `Usage` and `Pids` of a tree id Start or Foreground did not give in this process; `WatchExits` on a kernel without `pidfd_open` (before 5.3), where it is refused, or where `/proc` gives no boot and namespaces to read a start in (mounted with `subset=pid`, or a `boot_id` bound over), and `ThreadsOf` there too | a kernel older than 6.12, a processor other than amd64 or arm64 for all but `RunSignals`, or Landlock turned off or without its erratum 2 | nothing | `Busy`; a `/proc/loadavg` of fewer than three fields, or one it can't read when `sysinfo(2)` fails too | a `/proc/meminfo` it can't read or parse, or one with no `MemTotal` | no `/usr/bin/systemd-inhibit` or `/usr/bin/tail`, systemd not the init, or the hold refused, as polkit refuses an account with no active local session |
| macOS | `Limits.TreeMemory`, `Limits.Processes` and `Limits.Contained`; `Cmd.File`; `Cmd.Disclaim` where `responsibility_spawnattrs_setdisclaim` is missing, private Apple API that a macOS update can withdraw; `JoinTree`; `ThreadsOf`; `Usage` and `Pids` of a tree id Start or Foreground did not give in this process | a `sandbox-exec` that cannot start or set its profile | nothing | `Busy`; an unreadable `vm.loadavg` | an unreadable `hw.memsize` | no `/usr/bin/caffeinate` |
| Windows | `Cmd.Disclaim`; `Limits.Contained`; `Cmd.File`; `ChildrenCPU`; `ThreadsOf`; `Interrupt` of a live tree; `Fore`'s `Forward` and `Grace`; a `Grace` without `Terminal` and a console; a `Path` with a drive and no root, or a root and no drive; a file that is not an `.exe` or `.com`; `Stop`, `Interrupt`, `Usage` and `Pids` of a tree id another session gave, with `ErrOtherSession`; `Cmd.AllowBreakaway` with any `Limits`; `Detached.Breakaway` from a job that doesn't let the tree go, with `ErrNoBreakaway`; `Detached.Priority` of `PriorityReset` from a job that holds its processes to another class | every run | a task that holds a `%` | every `Read`, as Windows keeps no load average; `Busy` on a machine of more than one processor group | a `GlobalMemoryStatusEx` that fails or gives a total of 0 | nothing |
| FreeBSD and other Unix | as macOS, and `Cmd.Disclaim`, `Cmd.Priority` of `PriorityLow`, `Cmd.Memory`, `Cmd.EndWithParent`, `Detached.EndWithParent`, `Start`, `Foreground`, `Stop`, `Interrupt`, `Usage`, `Pids`, `EndTree` and `EndTreeID`; `StartOf`, `Table`, `SelfAndChildren`, `Cmdlines`, `CmdlinesContext`, `Footprint`, `SwitchesOf` and `WatchExits`; `Attach`, as the system gives no figure, wrapping `ErrRefused` and `errors.ErrUnsupported` | every run | every call | every read | every read | every `Hold` |

A refused `Run` wraps `ErrRefused`, and so does a `Run`, `Start` or `Foreground` whose program could
not be started, with the system's own error inside; on Windows a start that fails once the program may
have run doesn't. Where the cause is the program's own, as a `Path` that names no file, a file that is no
program or a `Dir` that is gone, the error matches `ErrNotStarted` as well. A cause
that is the host's, as no process or memory left, doesn't match it, nor does a `Cmd` go-proc refuses for
what it asks. On Windows a `Path` that is there and is no `.exe` or `.com` is refused so, matching
`ErrBatch` or `ErrNotProgram`; one that isn't there is a missing program, whatever its ending. On macOS
a `Disclaim` or `PriorityLow` program that could not be started is refused in the same way. Such a program
is started through the caller's own binary, as its file is at the run, so a caller that runs on while its
file is replaced starts it through the new one. A caller built with v0.36.0 to v0.50.0 keeps what those
gave, a `Disclaim` run's code 127 too, until it restarts. One built before v0.36.0 is not served: restart it
with the upgrade. One built with this version whose file goes back to one built with v0.24.0 to v0.50.0 gets
`ErrRefused`, with nothing started, until it restarts; a `Foreground` run at `PriorityLow` then also prints
the old shim's line on the caller's stderr. A priority that
couldn't be lowered matches `ErrNotHeld` as well, and a program that couldn't be started doesn't, so
`ErrNotHeld` tells the two apart. A call this system has no way to make wraps
`errors.ErrUnsupported`; `sandbox`'s refusals match `ErrNoBlock`, `service`'s `ErrAbsent` (a
Windows task that holds a `%` matches `ErrPercent` instead, and neither of the others) and
`load.Read`'s `ErrNoAverage`; `load.Busy`'s and `awake`'s match `errors.ErrUnsupported` alone. On macOS, `Cmd.Memory` counts an app's XPC helpers by their responsible process, which `responsibility_get_pid_responsible_for_pid` gives, private Apple API too: where a macOS update withdraws it, `Memory.Responsible` is -1 and the set is the program and its descendants alone. The package docs say exactly what each
bound holds on each system.

How a program ended, `Result.End`, by system:

| System | `Result.End` |
|---|---|
| Linux, macOS and other Unix | an exit, with `Code`, or an end by a signal go-proc didn't send, with `Signal` naming it |
| Windows | an exit, with `Code`, or an exit code of 0xC0000000 and above, an NTSTATUS error such as an access violation, with `Status`; a program ended by `TerminateProcess` with a lower code reads as an exit with that code, as no library can tell the two apart, and so does an unhandled exception of warning severity, such as STATUS_BREAKPOINT (0x80000003) |
| every system | `EndNone` for a run go-proc refused or ended, its error saying why |

`Result.ShellStatus()`, and `ForeResult`'s, is the status a shell reports for the run, so a caller
that exits with its program's status names no system's type: `Code` for an exit; on Unix 128 and
the signal's number for an end by a signal, 143 for SIGTERM and 137 for SIGKILL; on Windows the
32-bit exit code as an int32, as cmd.exe gives it in ERRORLEVEL, so 0xC000013A is -1073741510; and
-1 for `EndNone`, the status no shell gives.

What the tree still held when `Result.Left` is true, `Result.Held`, by system:

| System | `Result.Held` |
|---|---|
| Windows | each process of the job that counted, with its pid, image and parent, and why: a console host that didn't end within the wait, a process that is no console host Windows started for the tree, or one entry for a read that failed; then, by its pid alone, each process the run killed that hadn't ended five seconds later; the images are the tree's own text, 4 KiB of them in all, and `HeldProcess.String` prints each one quoted |
| Linux, macOS and other Unix | nothing: `Held` is nil |

What `EndTree` and `EndTreeID` can't reach, by system, and so what `Foreground`'s end of what a
program left can't reach. Everywhere, that includes a process that left
the tree before their first read by a double fork whose middle process had already exited, and a
process that runs as another user:

| System | Out of reach |
|---|---|
| Linux | a process that left the tree after every ancestor of it in the tree had exited, so init or a subreaper took it, unless it shares a run's cgroup with a process the read found, since `cgroup.kill` ends that cgroup whole; a process that a `/proc` mounted with `hidepid` hides |
| macOS | a process that left the tree after every ancestor of it in the tree had exited, so launchd took it |
| Windows | a process a system service starts on the tree's behalf (WMI, Task Scheduler); a process that left the tree's job, as `Detached.AllowBreakaway` or `Fore.AllowBreakaway` lets it, once its parent has exited, while one whose parent still runs in the tree, as read when it is called, is ended by `EndTreeID` too; a program with no console can't be sent a signal it can catch, so each process is ended at once and the grace isn't waited |

## Names that say less than they do

- `proc.Bare()` isn't empty: it keeps `PATH`, `LANG` and the home variables, and the names you pass.
- `proc.HomeEnv(root)`, added to it, gives a child a fresh home of its own, and
  `proc.HomeEnvCache(root, cache)` one that keeps its cache folder between runs,
  for a program that finds it by `XDG_CACHE_HOME`.
- `proc.Holds(cmd)` is a dry run. It returns the error `Run` would give `cmd`, without starting anything.
- `proc.Stop` kills at once. `proc.Interrupt` is the one that asks a tree to stop.
- `Result.Left` is about processes, not output: the program exited while its tree still held one.
