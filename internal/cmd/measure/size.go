package main

import (
	"bytes"
	"io/fs"
	"strings"
)

// Ceiling is the most non-test Go lines the module may hold, as Size counts them. It is a measured
// count: the figure Size prints for the tree at the head of the change that last raised it, with no
// headroom. A change that takes the total past it lands only once a cut has paid for it, or once the
// change itself raises Ceiling to its measured count, in a commit that says what the added lines
// are for. The module's size is held there so a pull request past the ceiling fails at its own head,
// not at the tag. 12654 is 12586, the 60 lines of gitenv's hook event pins, HookKeysArgs and
// NoHook, and 8 lines of their docs: the pins hold from git 2.55, not on 2.54.x, NoHook reads no
// submodule's configuration, and its error quotes the key. 13975 is main's 13788, with EndTree,
// EndTreeID and Foreground, and the 187 lines of proc's ready check placing each thread's cwd, root
// and folders by mount id, and refusing a folder below the caller's cgroup mount and a thread that
// holds or maps an io_uring. 14037 is that 13975 and the 62 lines of the ready check refusing a
// socket with descriptors queued in it, a handed one included, and the limit's statement of it.
// 14260 is main's, with a run's kill reaching every process descended from its program. 14966
// is that 14260 and the 706 lines of proc's memory sampling of a run's process set and
// Cmd.Disclaim, its darwin shim's set-id refusal among them, which reads a Windows process's
// creation time through EndTree's createdAt. 14994 is that 14966 and the 28 lines of TempEnv,
// the temp variables naming one folder, and ErrTempEnv. 15409 is that 14994 and the 415 lines of
// the memory package (332) and load.Online (83). 15931 is that 15409 and the 522 lines of proc's
// process table: StartOf, Table and Footprint, which read no process's arguments, and Linux Table
// leaving out a process whose stat it is refused, as under hidepid=noaccess. 15938 is that 15931
// and the 7 lines of the ready check's limit naming a binder transaction, which holds a file in
// flight that it does not see. 15948 is that 15938 and the 10 lines of a sampling tick keeping the
// last responsible answer macOS gave, for a root on its way out that it gives none for. 15912 is
// that 15948 less the 36 lines the memory sampling's own list of the system's processes held on
// each system: it reads the ending's (processTable) instead. 15897 is that 15912 less the 15 lines
// of the stubs every system but macOS held, now held once. 15890 is that 15897 less 7: Table, the
// ending and the rest walk one listing of the processes on Linux (pidsBelow) and one on Windows
// (eachProcess). 16099 is that 15890 and the 209 lines of service's Start, Restart and Detail:
// each system's argv for them, and the reading of systemctl show's seven properties and of the keys
// launchctl print prints for a job, as launchd gives no machine answer for a pid. 15662 is that
// 16099 less the 437 lines of gitenv (297) and gitenv/gittest (140), which left for go-gitrun one
// release after they were marked Deprecated. 15642 is that 15662 less 20: one listing of a proc
// folder (names) for pidsBelow and threadsOn, one opening of a live Windows process (onLive) for
// two, onProcs by withProcs, and two wrappers gone from the runtime: uncoveredCgroups, and
// loadFolders, now a test's helper. 15696 is that 15642 and the 54 lines, on Windows, of a
// test's seam that makes each count of a run's job one high (19), Left read false where the job's
// listing, read after a count that lags, holds no process but the leader (6), and the run's group
// holding a handle of its program until its job is read, so the program's pid in the job's listing
// names no other process (29). 15793 is that 15696 and the 97 lines of service's System
// scope: the computer's manager on each system, its folders, and the refusal, before anything is
// written, of a caller who is not root or elevated. 16005 is that and the 212 of service's
// Description: one program said once and rendered as each system's unit (through go-systemd's
// serializer), plist or task, with the refusal of what the system cannot hold. 16041 is that and
// the 36 lines, on Windows, of a System task's folder and task.xml owned by Administrators and
// granting it and SYSTEM alone, so the caller's token that is not elevated cannot rewrite them.
// 16108 is that and the 67 lines, on Windows, of an elevated caller's task folder of either scope
// being the Administrators' and SYSTEM's, in the system's own temp folder, a temp folder on a
// remote volume refused, and admin wanting Administrators enabled in the token. 16120 is that and
// the 12 of a Linux account written into User= as it is, and refused where it cannot be. 16129
// is that and the 9 of a System task registered with a protected DACL granting Administrators and
// SYSTEM alone, not the Task Scheduler root folder's, which grants the built-in Administrator.
// 16149 is that and the 20 of an install on Windows refused to a token elevated without the
// Administrators group, whose task folder could be neither the user's own nor the Administrators'.
// 16151 is that and the 2 lines of service's package doc naming what it is built on.
// 16758 is that 16151 and the 607 lines of a Windows program made in
// its jobs by CreateProcess's job list (born), passed what exec.Cmd passes it, and of the Leader
// that Tree.Leader now is, killed, signalled, waited on and released on each system. 16778 is that
// 16758 and the 20 lines of the Unix leader's Wait seeing the exit with the pid still held, then
// marking the leader ended and reaping it under the lock Kill sends under. 16825 is that 16778 and
// 47: the Unix leader's Wait giving its exit wait's error and reaping nothing, with each system's
// exitWaits (23); the Windows Leader closing its handle when it is collected, by a cleanup that
// closing it stops (16); and the Leader's docs saying both (8). 16853 is that 16825 and 28: the Unix
// leader ended as a reap ends it when its exit wait answers ECHILD, reaped elsewhere, so no send goes
// to its pid and each Wait gives that error (26), and the docs saying so (2). 16884 is that 16853 and
// 31: on Windows, a console host waited for whose own handle says it has ended is not held, its
// handle kept open until the job's count and listing after the wait are read (24), and jobLeft's
// view of a job named on its own, so a test can drive the real calls (7). 16896 is that 16884 and
// 12: each such host's handle read for its end once the wait returns, before that count and
// listing, so a host that ends only after the listing is held (8), and Result's docs saying what
// Left and Held give on Windows (4). 17029 is that 16896 and 133: a leader reaped elsewhere found
// so by its reap's ECHILD, as macOS and the BSDs find it, giving the same error (12); Wait's doc
// naming two Waits racing a reap (6); and on Linux the Leader sending by the pidfd clone gave, held
// where a signal 0 by it is taken (61), with no pidfd on the other Unixes (14), its close as the
// leader ends (23), detach asking clone for it (11) and the docs saying which a Leader goes by (6).
// 17040 is that 17029 and 11: a probe's EPERM dropping the pidfd only where a signal 0 by the pid
// is taken (9), and Kill's doc saying so (2). 17043 is that 17040 and 3: the pidfd asked again
// after the pid's signal 0 is taken, kept where the leader ended between the two. 17068 is that
// 17043 and 25: on Linux the Leader taking a copy of the pidfd os took from clone, and setting no
// PidFD itself (23): the copy made by os's WithHandle (18), clonePidfd and detach taking it with the
// docs saying so (3), and the other Unixes' clonePidfd taking the same arguments (2); and a probe's
// EPERM dropping the pidfd only where the second probe is EPERM again, the docs saying so (2).
// 17136 is that 17068 and 68: on Windows the job's listing read again with its count while it
// holds fewer processes than the count, up to listingReads, and Left true at the last read with
// each process it holds and one HeldUnread entry (47); the Windows view's pause between those
// reads, and a test's count lag on the job's first two counts alone (12); and Result's docs
// saying so (9). 17427 is that 17136 and 291: Attach, sampling a process the caller did not start
// and its tree on the sampler a run's Sampling uses, its Sampler with Done and Stop, its refusals,
// a tick that reads the process's own figure gone or refused ending it, and its hold of the
// process by its start, with a test's seams and the docs saying so (182); on Linux that hold by a
// pidfd, by the start where pidfd_open is refused (40); on Windows by a handle that may only query
// the process and is not inherited, an open Windows refuses wrapping os.ErrPermission (35); on
// macOS by the start the system's live entry gives, a dead one no process (28); and on other
// systems by StartOf (6). 17529 is that 17427 and 102: on Windows a tree id carrying its
// session, which Stop, Interrupt, Usage, Pids and EndTreeID check before any job is opened, an id
// of another session ErrOtherSession and one with no session or a malformed one refused, read
// through a session reader passed in (detach_windows.go 74, usage_windows.go 13,
// foreground_windows.go 3), and TreeID's docs and ErrOtherSession in detach.go (12). 17540 is that
// 17529 and 11: the hold by a start time moved to a file every system but Windows builds, as
// Windows holds a handle (3), and hostsAlone's held where no process is waited for in a function
// of its own (8). 17509 is that 17540 less 31: comments that restated the code or the public docs
// removed, in pidfd_linux.go (13), jobleft.go (11), treeleader_other.go (5) and detach.go (2).
// 17486 is that 17509 less 23: the stubs proc_unix.go and proc_other.go each held for every system
// but Windows in start_other.go (13), leading.lose folded into wait (5), errZeroEvery into attach
// (2), and jobOf leaving to ParseUint the checks it makes (3). 17501 is that 17486 and 15: on
// Windows the run's job held to TreeMemory once its program is made in it and before it is resumed,
// so a limit below what the image commits ends the run WhyLimit, not its start (proc_windows.go).
// 17859 is that 17501 and 358: the keep package, one child run through proc for each item of a
// list read every Every, ended when its item leaves or changes and run again after Again, with its
// Set, Exited, errors and docs (keep.go 347); and proc's ErrNoGrace, the Grace's refusal a caller
// matches without asking the system's name, with its doc (run.go 11). 17891 is that 17859 and 32:
// a program killed by a signal go-proc did not send is given to Ended as Exited when that death is
// all proc.Run's error says, any other fault joined to it given as proc's error (keep.go 32).
// 17946 is that 17891 and 55, all keep.go's: a list with a value == cannot compare refused as a
// list that cannot be read, so match never panics comparing two (7); a program proc left running,
// WhyUnkillable, holding its key, with ErrRunsOn and Keep's return naming each such key (44); and
// the docs of a child's Timeout, MaxOutput and writers (4).
// 18381 is that 17946 and 435 of service: a Description's Dir, Log and RestartDelay rendered on
// each system or refused where it cannot carry them (describe.go 72); Plan.Log and its check
// (plan.go 21); the log made owner-only before the unit is written (log_unix.go 43, log_other.go
// 11, install.go 10 with the plist walk the two readers share); and Program, reading a stored
// unit's ExecStart= or a plist's program back as systemd or launchd reads it (program.go 278).
// 18579 is that 18381 and 198: memory.Read on Windows, Total and Available by GlobalMemoryStatusEx,
// SwapUsed by the page files' pages in use and Boot by the tick count, each figure checked
// (memory_windows.go 164), load.Online on Windows by GetActiveProcessorCount and its refused Read
// (load_windows.go 25), and memory's and load's docs naming Windows (9).
// 18778 is that 18579 and 199 of service: a Description's one socket, parsed and rendered as a
// Name.socket unit or launchd's Sockets, or refused (describe.go 110); the socket unit enabled with
// its service, asked for with it and dropped before it, a failed stop kept when the disable ran
// (install.go 60, argv.go 21); and a socket unit's name held to the names the package takes
// (plan.go 8). 18785 is that 18778 and 7: a Linux unit file's checks moved out of checkFiles into
// checkUnitFile, its own function, so checkFiles stays within the lint's bound (plan.go). 18810 is
// that 18785 and 25, for the same bound: render's checks and its plan for each system moved into
// checkFields and planOn (describe.go 15), and install's plist and its closing check into
// installPlist and installed (install.go 10). 18910 is that 18810 and 100 of service, in install.go
// and argv.go: on Linux the socket unit Name.socket that an earlier plan of the Description wrote and
// the plan no longer names, found in the scope's folders, stopped, disabled and removed by Install and
// Remove before the reload, and asked for after it (dropOrphan, orphanGone, orphanOf), with their docs.
// 18971 is that 18910 and 61 of service: Plan.Socket, its check and its doc (plan.go 13), set from
// the Description's socket, with the sentence that a path's folder is the owner's alone (describe.go
// 13), and Install's refusal of a socket path where an entry other than a socket is (install.go 35).
// 19035 is that 18971 and 64 of install.go: on Linux, Install stops a socket unit whose file changed
// and the service that holds its socket before it starts them anew (restage, fileOf), and holds
// each socket unit to active after the install.
// 19433 is that 19035 and 398, the awake package: Hold, its checks of the pid and ctx and its end
// at ctx's end (awake.go 106); on macOS and Linux the helper, caffeinate -i -w or systemd-inhibit
// over tail --pid, found by its fixed path and run through proc (helper_unix.go 72,
// helper_darwin.go 23, helper_linux.go 38); on Windows a power request cleared at the end of a wait
// on the pid's handle, bound from kernel32 (awake_windows.go 119); the program's name the hold
// gives (program.go 19); and the refusal where there is no way (awake_other.go 10, noway.go 11).
// 19493 is that 19433 and 60 of awake: on Linux, Hold returns once systemd-inhibit's shell writes its
// line, as logind holds the lock, and a helper that ends first is the system's refusal, matching
// errors.ErrUnsupported (helper_unix.go 39, helper_linux.go 10, helper_darwin.go 4, awake.go 7).
// 19514 is that 19493 and 21: proc.Elevated, root's effective user id on Unix (elevated_other.go
// 10) and the token's elevation on Windows (elevated_windows.go 11), moved out of service, whose
// copy goes (admin_other.go less 3, admin_windows.go 1, host.go 2).
// 19621 is that 19514 and 107 of service: Stop, launchd's label asked for before its bootout, and
// Start's not-installed error for a label launchd does not hold (run.go 74); a booted-out label
// whose plist is the plan's, read as installed and bootstrapped by Start and Restart (install.go
// 23, plan.go 2); Stop's argv on each system, the plan's socket units stopped and started with
// its unit on Linux (argv.go 5); and elevated, proc.Elevated asked for the host (host.go 5).
// 19640 is that 19621 and 19 of the second review: Stop's refusal, booting nothing out, of a label
// launchd holds whose plist is not the plan's (run.go 6); a timer's service stopped with the timer
// on Linux (argv.go 11); and Hold's doc naming Windows' access denied (awake.go 2).
// 19700 is that 19640 and 60 of service: HostManager, the manager every call drives, its Manager
// type, constants and String, and managerOf, the choice toolOf's ErrAbsent is now made by
// (manager.go 60).
// 19805 is that 19700 and 105, the kernel package: Read's release and version, by uname(2) on Unix
// (kernel_unix.go 18) and RtlGetVersion on Windows (kernel_windows.go 14), refused elsewhere
// (kernel_other.go 13); WSL, the "microsoft" check of the running kernel on Linux and false
// anywhere else (wsl_linux.go 10, wsl_other.go 8); and the package's docs and types (kernel.go 42).
// 19975 is that 19805 and 170 of memory: InUse, the memory in use as each system's own tools count
// it (memory.go 10); on macOS by host_statistics64 through libSystem with no cgo, its two imports,
// trampolines' addresses and refusals (libc_darwin.go 86), and its decode at the header's offsets
// (memory_darwin.go 52); on Linux and Windows as Total less Available (inuse.go 20,
// memory_linux.go 1, memory_windows.go 1). 19976 is that 19975 and 1 of memory's doc: a darwin/amd64
// build that Rosetta translates is not shown to give correct page-count figures (memory.go 1).
// 20015 is that 19976 and 39 of proc: ShellStatus on Result and ForeResult, a shell's status for a
// run (shellstatus.go 28), and a signal's 128 and its number on Unix, none on Windows
// (ending_unix.go 8, ending_windows.go 3).
// 20380 is that 20015 and 365 of proc's Cmdlines, each readable process's pid and arguments, from
// the listing Table's systems already take: its type, refusal, error past its budget and doc, with
// its bounds and the read that can block (cmdline.go 72), the listing held to 64 MiB in all, read
// in order of pid (cmdline_budget.go 43), macOS's kern.procargs2 read twice and parsed
// (cmdline_darwin.go 74), Linux's cmdline below the checked mount, read to 1 MiB and a byte and
// counted to 65,536 arguments (cmdline_linux.go 81), Windows' command line by
// NtQueryInformationProcess, its UNICODE_STRING checked within the bytes written, split by
// DecomposeCommandLine (cmdline_windows.go 89), and the refusal elsewhere (cmdline_other.go 6).
// 20402 is that 20380 and 22 of awake: OutlivesCaller, true where the helper runs on past its
// caller (helper_unix.go 6), false where the power request ends with it (awake_windows.go 6) and
// where no hold is made (awake_other.go 5), and Hold's and the package's docs naming it
// (awake.go 5).
// 20536 is that 20402 and 134 of proc: Usage and Pids on Linux and macOS, each id Start and
// Foreground give kept with its members' last CPU reads, and the tree read from one Table as the
// leader's process group (usage_group.go 106); the refusal on the other Unix systems, apart from
// JoinTree's (usage_none.go 21, usage_other.go -6); the docs of Usage, Pids and TreeUsage.CPU
// (usage.go 11); and the ids kept as Start and Foreground give them (detach_unix.go 1,
// foreground_unix.go 1).
// 20538 is that 20536 and 2 of Cmdlines' doc: a caller given ErrCmdlinesBudget can't read a
// process's absence from the partial list as its end (cmdline.go 2).
// 20568 is that 20538 and 30 of TreeUsage.Unread and the gone mark: the field, with its doc and
// Usage's naming macOS's refusal of another user's CPU and Linux's hidepid (usage.go 9); the
// count of members whose CPU was refused, and the tree marked gone only when kill(-pgid, 0) also
// answers ESRCH, the listing and that probe as membersOf's parameters (usage_group.go 21).
// 20570 is that 20568 and 2 of Usage's doc: a process Linux hides under hidepid beside one it
// shows is counted in neither Live nor Unread, so the tree can read as stalled (usage.go 2).
// 20638 is that 20570 and 68 of proc: StopContext, the context a stop signal ends, with its doc and
// the filter of ignored signals it shares with Foreground (stop.go 41); the stop signals on Unix
// (stop_unix.go 14) and on Windows (stop_windows.go 15); and Foreground's default Forward built
// from them (foreground_unix.go -2).
// 20655 is that 20638 and 17 of the kernel's page size: kernelPageSize, vm.pagesize with a size of
// 0 refused, which Available and InUse multiply by, not hw.pagesize, the task's, 4096 in a
// darwin/amd64 build that Rosetta translates (memory_darwin.go 16, memory.go 1).
// 20674 is that 20655 and 19 of Usage's per-tree sum: an ended member's CPU folded into one sum
// and its entry dropped at the first read that no longer lists it (usage_group.go 18), and
// Usage's doc naming a process that leaves by setpgid and rejoins (usage.go 1).
// 20840 is that 20674 and 166 of Cmd.Stream: the field, its doc and Stdout's naming it, its
// refusal with no writer, the copy's own 32 KiB buffer, the capped stream that counts what it
// gives and cuts before it hands off, and the drain that owes a copy waiting on its writer the
// asking (run.go 88); the sink's hand-off with no copy that waits until the writer has it, and
// lets go when the writer fails or a run refused after its start drops it (sink.go 76); and the
// test seam that is handed what a sink holds (limits.go 2).
// 20867 is that 20840 and 27 of the drain asking an owed copy's pipe once its put returns, with
// no look again, so a writer gets at most one read more past wait whoever wins the race to the
// next put (run.go 27).
// 20908 is that 20867 and 41 of Drain's clock under Stream, which runs only while the copies read
// and stops while a put waits on the writer, told by each put's beginning and return, and the docs
// that give the bound past Drain for a pipe held and one nobody holds (run.go 52); and the sink's
// own flag of a waiting put, which the copy's now stands for (sink.go -11).
// 20912 is that 20908 and 4 of the clock looked at again once a copy ends, whose last telling the
// drain no longer takes, and the clauses for asynctimerchan and Linux's pipe-max-size (run.go 4).
// 20978 is that 20912 and 66: the Linux probe made under Folders.Probe, a folder the caller names
// outside the folders held, checked as a folder is and refused with ErrUsage beneath them, and a
// folder whose probe socket paths could outgrow sun_path refused by name and length before
// anything is made, by Check and the run alike (sandbox.go 49, kernel_linux.go 17). 21044 is that
// 20978 and 66: on macOS the metadata of each folder above a held folder, by its literal name as a
// parameter of its own and no clause when there is none, so a held program resolves a path beneath
// its folders (sandbox.go 39); and Programs, the system's own programs the block starts, from the
// constants it starts them by (sandbox.go 18), each system's row in its own file (system_darwin.go,
// system_linux.go and system_other.go, 3 each). 21057 is that 21044 and the 13 lines in
// which proc's Bare and the Env fields of Cmd and Detached name the variables Windows changes in
// every program's environment, as a row has measured them (run.go 12, detach.go 1). 21300 is that
// 21057 and 243 of Cmdlines' bound on each process's read: the reads, each in a goroutine the
// listing leaves past a second, one at a time for a pid and 64 at once in all (cmdline_bound.go
// 115), the error naming each pid left unread, its sentinel, and Cmdlines' doc of the bound in place
// of the one it said was not built (cmdline.go 59), the unread pids gathered and joined with the
// budget's error (cmdline_budget.go 24), Linux's proc mount descriptor held by each read begun and
// closed by the last (cmdline_linux.go 39), and each system's read begun as the gate asks
// (cmdline_darwin.go 2, cmdline_windows.go 4). 21859 is that 21300 and 559 of the two priorities:
// proc's Priority, its values, its doc of each system's way and the macOS helper's contract and
// cost, its refusals, a set-id caller's on macOS among them, shared by Run and Foreground, and the
// nice it lowers to (priority.go 94); Linux's start on a locked thread that lowers its own nice first
// (priority_linux.go 62); Windows' class, given as the program is made and never above an idle
// caller's, and a start refused where the caller's cannot be read (priority_windows.go 55); the
// refusal of the other Unix systems (priority_other.go 20); macOS's start through the shim, its
// ends handed after a clipped ExtraFiles, the program's environment written on a pipe, and the
// report read by a check Run makes with its other starts, the shim killed by signalPid for Run to
// reap (priority_darwin.go 118), the shim's mode word and argv with no environment in it
// (disclaim.go 23) and its read of the environment, whole or refused, and its lowering of its own
// nice, read back, before the exec, with a set-id shim refused before it reads its argv
// (libc_darwin.go 114); the field and its start and check in Run (run.go 15); Fore's Priority, its
// refusal and the shim built for it on macOS (foreground.go 16), and Foreground's start and check, the
// group killed on the shim's report (foreground_unix.go 3), and the class around admit
// (foreground_windows.go 4); and service's Priority, its refusal and each system's keys
// (describe.go 35). 21906 is that 21859 and 47 of the signals a caller ignores, kept through the
// macOS shim: the caller's word of them (priority_darwin.go 16), its place in the shim's argv
// (disclaim.go 1), and the shim's read of it, refused where it is not one Run writes, and its ignore
// of each before the exec (libc_darwin.go 21); each other system names none (priority_linux.go,
// priority_other.go and priority_windows.go, 3 each). 21938 is that 21906 and 32 of the shim's
// environment, handed to it as os/exec gives one, the last entry of each name, and refused before
// any start where an entry holds a NUL (priority_darwin.go 32). 21949 is that 21938 and 11 of a
// PriorityLow start refused where the caller's binary's file is set-user-id or set-group-id, as the
// shim, an exec of that file, would start nothing there (priority.go 11). 21952 is that 21949 and 3
// of the signal word's bound as a typed constant, so that no conversion to syscall.Signal reads as
// a send of a signal (priority_darwin.go 3). 22278 is that 21952 and 326 of CmdlinesContext, a
// listing bounded by the caller's context, which reads as Cmdlines does where there is no deadline
// and with its reads begun in pid order, none waiting on another, until a deadline: 196 of the
// listing that keeps the budget in pid order whatever order its reads end in, waits on each read to
// its second, one after another, or each to the deadline, and under a deadline waits for a read it
// can't join to end before it begins its own (cmdline_budget.go), 33 of CmdlinesContext itself and
// its doc, and of how the cap counts (cmdline.go), 91 of the read gate's wait for a slot under a
// deadline, of a left read, which gives its result to no later listing, and of the cap that stops a
// listing with no deadline only where its reads are stalled (cmdline_bound.go), and 6 of the context
// handed to each system's listing (cmdline_darwin.go, cmdline_linux.go, cmdline_other.go,
// cmdline_windows.go). 22341 is that 22278 and 63 of a darwin group's listing in one sysctl, one
// walk of the kernel's process list where x/sys's listing makes two, into a buffer of four that
// is probed for its size and grown only where the group outgrows it, and listed as x/sys lists it
// past its tries (leader_darwin.go 51), and of the libSystem sysctl it calls and its wrapper
// (libc_darwin.go 12). 22408 is that 22341 and 67 of OwnCPU, this process's own CPU time, user
// and system, its children left out: the name and its doc (own.go 14), getrusage(RUSAGE_SELF) on
// Unix (own_unix.go 14) through a getrusage read it shares with ChildrenCPU (children_unix.go 5),
// GetProcessTimes of this process's pseudo-handle on Windows (own_windows.go 18), and the refusal
// of every other system (own_other.go 16). 22419 is that 22408, 2 of the group's listing
// function, which a test of the package adds to one listing of an end (proc_unix.go 2), and 9 of
// Hold's refusal, on Windows, of a pid whose process has exited though a handle keeps it
// (awake_windows.go 8), and its doc (awake.go 1). 22730 is that 22419 and 311 of SwitchesOf, a
// process's context switches: the names, their doc and the range check (switches.go 51), the sum
// over each living thread's status below /proc/<pid>/task (switches_linux.go 86), pti_csw of
// proc_pidinfo's PROC_PIDTASKINFO (switches_darwin.go 26) through the libSystem call, its
// constants and its import (libc_darwin.go 25), the sum over each thread's count in
// NtQuerySystemInformation's process list (switches_windows.go 114), and the refusal of every
// other system (switches_other.go 9). 23573 is that 22730, 823 of WatchExits, one
// event for each watched process's exit, with no polling loop: the watcher, its delivery, its two
// reads of each start, the refusals of the zero Born and of a pid read as none that answers, and
// their docs (exitwatch.go 282), kqueue's NOTE_EXIT and the kill of 0 that waits out an exec on
// macOS (exitwatch_bsd.go 124), a pidfd for each process in one epoll set and the refusal of a
// thread's id on Linux (exitwatch_linux.go 161), process handles waited on in groups of 63 on
// Windows (exitwatch_windows.go 237), no exec to wait out elsewhere (exitwatch_noexec.go 6), and
// the refusal of every other system (exitwatch_other.go 13), and 18 of the one open of a pid on
// Windows, which refuses the handle of pid+1 to pid+3 whose own pid is another, for StartOf, the
// table's reads, Attach and WatchExits alike (table_windows.go 18), and 2 of the same refusal by
// Hold on Windows (awake_windows.go 2). 23632 is that 23573 and 59 of memory's
// page counts, on macOS the free, speculative, inactive, purgeable and external pages of the
// host_statistics64 call InUse already made, decoded and checked, with Available their free,
// purgeable and external pages from that one snapshot (memory_darwin.go 26), the fields and their
// docs (memory.go 14), the comments of that call (libc_darwin.go 1), and their Unread lines on
// Linux and Windows (inuse.go 11, memory_linux.go 5, memory_windows.go 2). 23883 is that 23632
// and 251 of EndWithParent, a run's whole tree ended when its caller dies: the field and its doc,
// the refusal's check and the reaper's seam (run.go 33, limits.go 3), the /bin/sh reaper read from a
// pipe whose one end the caller holds, its start, hand-over and release (parent_unix.go 91), its
// start before the leader and its release before the reap (proc_unix.go 40), the leader's parent
// death signal on a held thread on Linux (parent_linux.go 30, parent_other.go 7), the refusal of
// every other system (parent.go 19, parentheld.go 7, parentheld_other.go 6), and nothing to hold on
// Windows, whose job already kills on close, and elsewhere (proc_windows.go 9, proc_other.go 6).
// 23919 is that 23883 and 36 of its second review: a reaper gone before it has the group ends the
// run at once by the run's own kill, and one lost while the run goes is the run's error, kept apart
// from the group's kills (proc_unix.go 18, run.go 4), the reaper's kill repeated until no process of
// the group is left (parent_unix.go 4), the test's hook before the hand-over (limits.go 3), the lost
// reaper's hook where there is no reaper (proc_windows.go 3, proc_other.go 3), and the death signal's
// comment (parent_linux.go 1). 23947 is that 23919 and 28 of SwitchesOf of the calling process on
// Linux read from getrusage's own totals, which keep an ended thread's switches, with its refusals
// of a failed or negative read (switches_linux.go 22), and Switches' doc of where each system's
// figure can fall (switches.go 6). 24031 is that 23947 and 84 of Detached.Priority, a detached tree
// started at the system's ordinary priority from a caller that runs low: PriorityReset, its doc and
// its refusals (priority.go 24), the field and its check (detach.go 7), the caller's nice read before
// the fork (detach_unix.go 9, priority_linux.go 7, priority_darwin.go 5, priority_other.go 5), and the
// leader's class on Windows, read back before the leader runs and refused where a job holds another
// (detach_windows.go 27). 24288 is that 24031 and 257 of a tree that leaves its caller's jobs on
// Windows, asked for on both sides: the read of the caller's own job, the second process that tells
// whether an outer one kept the leader, and the run's flag (breakaway_windows.go 139),
// Detached.Breakaway, Detached.AllowBreakaway with what it costs, ErrNoBreakaway and Start's doc
// (detach.go 40), Cmd.AllowBreakaway, its check and the package doc (run.go 28), the steps in a
// detached start and the flag of a tree that lets go what asks (detach_windows.go 25), the flag set on
// a guard and kept through each set of a job's limits (proc_windows.go 14), the refusal beside Limits
// (limits.go 3), the docs of the two trees that let nothing go (foreground.go 1, usage.go 1), and the
// group's nothing elsewhere (proc_unix.go 3, proc_other.go 3). 24291 is that 24288 and 3 of
// Detached.AllowBreakaway's doc: what EndTreeID still reaches of a process that left, and that one
// that left outlives a start that fails (detach.go 3). 24497 is that 24291 and 206 of
// Detached.EndWithParent, a detached tree that ends when its starter dies: the field with its doc and
// its check (detach.go 39), the reaper in a session of its own and the write end a dropped Leader
// does not close (parent_unix.go 66), its start before the leader, the hand-over of the group and the
// end of a start it fails (detach_unix.go 27), the guard job kept open on Windows (detach_windows.go
// 29), what Leader.Wait lets go between the exit and the reap, and Release never does
// (treeleader_other.go 21, treeleader_windows.go 15, treeleader.go 8), and Cmd.EndWithParent's doc of
// an exec (run.go 1). 24503 is that 24497 and 6 of Leader.Pid kept after Release, where it was -1 on
// Unix, with its doc (treeleader_other.go 3, treeleader_windows.go 2, treeleader.go 1). 24654 is that
// 24503 and 151 of load.Busy, how many CPUs are busy on Windows: the call, its checks and its
// arithmetic, with their docs (busy.go 94), GetSystemTimes and the refusal of a second processor group
// (busy_windows.go 43), the refusal elsewhere (busy_other.go 13), and the package doc naming it
// (load.go 1). 24829 is that 24654 and 175 of sandbox's block of signals alone: RunSignals and
// CheckSignals with their docs, the refusal where there is no block, the Linux steps, the macOS
// profile and its dry run, which Run's block shares, and the signal clauses in Run's own profile
// (sandbox.go 140), the macOS start that keeps each descriptor's mark (spawn_darwin.go 9,
// kernel_darwin.go 4), and each system's half (system_darwin.go 8, system_linux.go 8,
// system_other.go 6). 24924 is that 24829 and 95 of the wait on Windows for a killed job to be empty:
// the wait on the job's count and its bound (emptied_windows.go 34), Run's use of it (proc_windows.go
// 28) and Foreground's (foreground_windows.go 18), and the docs of what has ended when Run, Foreground
// and Stop return (run.go 10, foreground.go 1, detach.go 4). 25122 is that 24924 and 198 of a pid
// signalled only while it is this process's child, and of Windows' waits for a process to have ended:
// whether a pid is still an unreaped child (child_linux.go 27, child_darwin.go 25, child_other.go 14,
// libc_darwin.go 15), the end of a leader that cannot be named (detach_unix.go 57) and Foreground's use
// of it (foreground_unix.go 11), EndTree's wait (endtree_windows.go 22), the one bound Foreground's
// waits share (foreground_windows.go 16, emptied_windows.go 3), and their docs (detach.go 4,
// foreground.go 3, endtree.go 1). 25123 is that 25122 and 1 of the doc of what an ending on Windows
// gives with its error (detach_windows.go 1). 25262 is that 25123 and 139 of a run that asks, before
// each signal by its program's number, whether the program is still its unreaped child: the ask, its two
// answers but yes, and what a run's end does with each (proc_unix.go 106), the tree's read kept only
// after a yes and its members sent their own signal where the group's was withheld (nested_unix.go 10),
// each system's ask (child_linux.go 3, child_darwin.go 3, child_other.go 4), the macOS shim's kill asked
// for too (priority_darwin.go 5), and the docs of Cmd, WhyUnkillable and Left (run.go 8).
// 25276 is that 25262 and 14: Foreground's ask before it passes a signal on to its program's group
// (foreground_unix.go 12), and the third gap a run's ask leaves, in its comment (proc_unix.go 2).
// 25375 is that 25276 and 99 of Run's wait on Windows for each process it killed to have ended by its
// own handle: the handles kept and the wait for them (emptied_windows.go 44), when a run keeps, waits
// for and closes them (proc_windows.go 44), whether a job holds a process (breakaway_windows.go 3), and
// the docs of Run, Left and Held (run.go 8).
// 25504 is that 25375 and 129 of OnPath, whether a name is a program on a PATH the caller gives: the
// look, PathHit, ErrProgramName and their docs (onpath.go 69), what this user may execute on Unix
// (onpath_other.go 25), and a program and a shell's script told apart on Windows (onpath_windows.go 35).
// 25577 is that 25504 and 73 of the Landlock calls made in the module, so that sandbox brings no C into
// a program with cgo on: the calls, their numbers held to x/sys's and why they are not go-landlock's
// (landlock_linux.go 110), less what called it (kernel_linux.go 47), and the block's own ask for
// /proc/self/fd, its words and the docs (sandbox.go 10).
// 26050 is that 25577 and 473 of Enable and Disable, which set whether a unit starts at login and start
// and stop nothing: the two calls, a changed plan that needs a stop refused and a task's triggers set
// in its own XML (enable.go 348), the state read from the plist on disk and from the triggers, and the
// parts of Install the two calls share (install.go 92), ErrNoLogin (plan.go 20), Stop of a label whose
// plist is gone (run.go 9), and systemctl's enable with no --now (argv.go 4).
// 26257 is that 26050 and 207 of ThreadsOf, a process's context switches thread by thread on Linux:
// the call, Thread and their docs (threads.go 59), the read of each thread from its own folder held
// open (threads_linux.go 127), its refusal elsewhere (threads_other.go 9), and the split of a
// status's counts and of a stat's fields it shares with SwitchesOf and Table (switches_linux.go 2,
// leader_linux.go 10).
// 26260 is that 26257 and 3 of the docs of Restart and RestartOnFailure, which say what Task Scheduler
// runs again and what it does not (describe.go 3).
// 26358 is that 26260 and 98 of a read-write folder on macOS that grants what is beneath it and not the
// folder itself: the clause, the folders it names, the ask of their names before a run and the docs of
// Folders and Check (sandbox.go 63), the disk's name of a folder (kernel_darwin.go 28), and Check's own
// ask (system_darwin.go 7). 26367 is that 26358 and 9 of a read-only folder beneath a read-write one on
// macOS that is refused however its letters are written (sandbox.go 9). 26368 is that 26367 and 1 of the
// clause on mounts in the macOS profile that holds files (sandbox.go 1). 26470 is that 26368 and 102 of a
// folder on macOS named through a link or a ".." beneath a read-write one, which is refused: the refusal
// and its docs (sandbox.go 61), the walk of a folder told apart from a program's (program.go 15), each
// system's real path (system_darwin.go 7, system_linux.go 10, system_other.go 8) and the flag's doc
// (kernel_darwin.go 1). 26547 is that 26470 and 77 of the null device, which a program held to folders
// on Linux may read and write: its open, told by its descriptor (kernel_linux.go 45, landlock_linux.go
// 1), and its rule, the ask for it by RunHolding and Check, its words and the docs (sandbox.go 30, the
// netblock command's doc 1). 26591 is that 26547 and 44 of the same device on macOS: the profile's clause,
// the ask before a run and in Check, and the docs (sandbox.go 24), and the device told by its number
// (kernel_darwin.go 20). 26608 is that 26591 and 17 of a folder on Linux named through a link or a ".."
// beneath a read-write one, which is refused: the refusal, asked of the probe's folder too (sandbox.go
// 21), less what the walk of a folder no longer needs (system_linux.go 4). 26621 is that 26608 and 13 of
// the docs of RunHolding, which say how to name folders beneath one another and across calls (sandbox.go).
// 26745 is that 26621 and 124 of launchd's list of disabled labels, which Install, Enable, Query and
// Detail read on macOS: the read of the list, the refusal before anything is written and the docs
// (install.go 78), ErrOnDisabledList (plan.go 16), Detail's Enabled (run.go 12), a log refused before
// the list is asked (log_unix.go 12, log_other.go 2), and the argv and Enable's docs (argv.go 2,
// enable.go 2).
// 26787 is that 26745 and 42 of NarrowUmask, which takes the write right of group and others from what
// a process makes: the call and its doc (umask.go 20), the mask read and set (umask_unix.go 16), and
// nothing done where there is no umask (umask_other.go 6).
// 26843 is that 26787 and 56 of a failed start that is a refusal, and of a look at what a kill reached
// that could not be made, which reads Left: the wrap and the docs of ErrRefused, Run and Left (run.go
// 22), Windows's resume, which says whether the program may have run, and its failed start
// (proc_windows.go 15, detach_windows.go 2), the look (nested_unix.go 9), the other systems' failed
// start (cgroup_unix.go 4, proc_other.go 3, cgroup_linux.go 1, less cgroup_other.go's 3), and the docs
// of Start and Foreground (detach.go 2, foreground.go 1). 26847 is that 26843 and 4 of the docs of
// Check and CheckSignals, which say that on macOS the profile is first tried in the run's own dry run
// (sandbox.go). 27096 is that 26847 and 249 of a process whose state cannot be read, which counts as
// alive: the ending's ask, asked again in its waits and by the next end, its first read, made again,
// and its look (endtree.go 113, endtree_unix.go 11), Linux's read, which says which it could not read
// (endtree_linux.go 25), Foreground's ends and relay, and its docs (foreground_unix.go 57, foreground.go
// 3), Run's nested kill and Left (nested_unix.go 33, proc_unix.go 3, run.go 1), and the stand-in read
// of the tests (limits.go 3). 27178 is that 27096 and 82 of a program macOS's shim could not start,
// which is a refusal with the system's error: the report's form and its reading (priority_darwin.go
// 58), the shim's writing of it (libc_darwin.go 16), and the docs of PriorityLow, the shim's modes,
// ErrRefused and Disclaim (priority.go 3, disclaim.go 1, run.go 4). 27216 is that 27178 and 38 of a
// shim whose caller is of another version, as where the caller's file is replaced while it runs: the
// older mode words, served as their version did (libc_darwin.go 23, priority_darwin.go 4), and the docs
// of the shim's modes, Disclaim and PriorityLow (disclaim.go 3, run.go 7, priority.go 1).
// 27412 is that 27216 and 196 of service.Check, which says whether the system's manager runs here and,
// if not, why: the call, its doc and ErrNotRunning (check.go 130), the Task Scheduler service's state
// (scheduler_windows.go 36, scheduler_other.go 6), what it asks and where the user's systemd manager
// has its socket (host.go 23), and the package doc (plan.go 1). awake is as long as it was: its look
// for systemd is internal/systemd's now, which this does not count. 27414 is that 27412 and 2 of the
// docs of Check, on a Runner that gives systemctl another XDG_RUNTIME_DIR (check.go 1), and of
// ErrUsage, which Check gives too (plan.go 1). 27454 is that 27414 and the 40 of ProgramName and
// LocalProgramName, the other way of FileName, and their docs (filename.go). 27482 is that 27454 and
// 28 of CommandName, which takes .cmd, .bat and .com off too, its doc, and bareName, the one reading
// of a name it shares with ProgramName (filename.go).
// 27523 is that 27482 and 41 of service.Manager's Tool, KeepsDisabled and BootCommand, their docs and
// the tools' names, which each argv takes from there (manager.go).
// 27764 is that 27523 and 241 of service's Stored and Units, a unit's plan from its name and the names
// that start with a prefix: the calls, their docs, the folder's and schtasks' listings and the refusal
// of a plan with an empty file (stored.go 228), and Install, Enable, Disable, Stop and the plan's check
// taking such a plan or refusing it (enable.go 6, install.go 3, plan.go 3), with
// what Remove's doc says of one (install.go 1).
// 27770 is that 27764 and 6 of checkPlist, the plist's part of the plan's check in a function of its
// own (plan.go). 27771 is that 27770 and 1 of Units' doc, on a socket unit with no service file
// (stored.go).
// 27875 is that 27771 and 104 of the wait after service's bootout on macOS: the helper that boots a
// label out and asks until launchd holds it no more, ErrStillHeld, the bound and where it was read
// (bootout.go 88), Install and Remove going through it (install.go 10), Stop too (run.go 3), and the
// wait a test sets (host.go 2, argv.go 1).
// 27892 is that 27875 and 17 of service.Manager's DefaultPATH, the PATH launchd gives a unit with none of
// its own and no answer for the others, and its doc (manager.go).
// 27952 is that 27892 and 60 of proc's CommandNames, each command a name can mean on any system, its
// doc, the look for a drive's letter and the letters a Mac's disk takes for plain ones (filename.go).
// 27965 is that 27952 and 13 of docs alone, on the RestartDelay of a unit run again by hand: the field's
// (describe.go 4), Start's and Restart's (run.go 9).
// 28065 is that 27965 and 100 of a macOS group kill that can miss a process being forked: the look for
// one the kill missed, with where the kernel misses it (again_darwin.go 25, again_other.go 3,
// leader_darwin.go 6, proc_unix.go 19), Stop taking it (detach_unix.go 13), the reaper of EndWithParent
// with a script for Linux and one for the others (reaper_linux.go 12, reaper_other.go 23, 10 fewer in
// parent_unix.go), and the docs of what stays possible (run.go 4, detach.go 5).
// 28754 is that 28065 and 689 of the screen package: Read, its answers and their docs (screen.go
// 83), what the I/O Registry's values say (registry.go 140) and their reading through IOKit with no
// cgo (libc_darwin.go 259, screen_darwin.go 8), what a Windows session's say (desktop.go 95) and
// their reading (screen_windows.go 89), and the refusal elsewhere (screen_other.go 15).
// 28784 is that 28754 and 30 of proc's Fore.AllowBreakaway, which lets a process leave a Foreground run on
// Windows by asking: the field, what it costs and Foreground's doc (foreground.go 17), the tree's job and
// its guard made to allow it (foreground_windows.go 9), and the docs of Detached.Breakaway (detach.go 2)
// and the package (run.go 2).
// 28796 is that 28784 and 12 of the docs of Run, RunSignals and RunHolding, which say what stays set on the
// caller after an error (sandbox.go 12).
// 28802 is that 28796 and 6 of the probe's folder removed on the calling thread when the files are open
// (kernel_linux.go 5, sandbox.go 1).
// 28828 is that 28802 and 26 of the probe's folder removed before a ruleset that holds the files, each of its
// files then reached by /proc/self/fd (kernel_linux.go 11), and that step, its refusal and the docs of
// Folders.Probe (sandbox.go 15).
// 28885 is that 28828 and 57 of Foreground's context watched from its start on where macOS's shim starts
// the program: the read of the shim's report that the context's end cuts (priority_darwin.go 41), what
// foreTree does then (foreground_unix.go 8), the check's type (priority.go 4), and the docs of
// Foreground (foreground.go 3) and of Run's own way (run.go 1).
// 28894 is that 28885 and 9 of the pause between two kills of a leader that cannot be named: its field and
// the sleep given to it (detach_unix.go 8), and the doc of how long such a start may take on macOS, there
// and in Start's (detach.go 1).
// 29099 is that 28894 and 205 of ErrNotStarted: the error, its doc, its class and the ways to it
// (notstarted.go 60, notstarted_start.go 28, notstarted_unix.go 27), each system's errnos and the step
// that is the program's (cgroup_linux.go 44, born_windows.go 13, priority_darwin.go 12, child_other.go
// 7, proc_other.go 3), the seam of Run's pipes (limits.go 11), and Foreground's doc (foreground.go 1),
// less 1 of Run's (run.go).
// 29122 is that 29099 and 23 of a Path that is not there told as missing on Windows whatever its
// name's ending: the look, its step and the docs of ErrBatch, ErrNotProgram and Cmd.Path (run.go 22),
// and the doc of Detached.Path (detach.go 1).
// 29266 is that 29122 and 144 of Replace, which makes the process another program, and NarrowUmaskBy:
// the call, its refusals and what its doc says goes on into the program (replace.go 62), its exec under
// the lock a fork holds (replace_unix.go 23) and its refusal elsewhere (replace_other.go 14), the
// environment's list now shared with macOS's shim (env_unix.go 35, less 27 of priority_darwin.go), and
// the mask, its check and its docs (umask.go 28, umask_other.go 8, umask_unix.go 1).
// 29359 is that 29266 and 93 of service: what Check's error says to do where the cause is known
// (check.go 37, host.go 3), Units' listing of a socket unit with no service, but for a mask, and the
// docs of it and of Stored (stored.go 31), Stop of one (run.go 15), and the bytes systemd ends a line
// at, found for Stored as for a refusal (plan.go 7).
// 29360 is that 29359 and 1 of Table's doc, on a process that ended and is not yet reaped (table.go).
// 29847 is that 29360 and 487 of Detached.LeaveUnitBy, a tree on Linux in a systemd scope of its own: the
// start through systemd-run and its refusals (leaveunit_linux.go 268), the shim that sees that it is in
// the scope and execs the program (leaveshim_linux.go 164), the field's and ErrNoLeaveUnit's docs
// (detach.go 32), its seams (detach_unix.go 14) and the Unix that has none of it (leaveunit_other.go 9).
// 29891 is that 29847 and 44 of Detached.LeaveUnit, for which Start finds systemd-run itself: the lookup and
// the refusal of both fields at once (leaveunit_linux.go 26), the field's doc, to which LeaveUnitBy's moved
// (detach.go 13), and the paths looked at (detach_unix.go 5).
// 29954 is that 29891 and 63 of service's Description.Title: the field's doc, its refusals and its line in a
// unit and a task (describe.go).
// 30074 is that 29954 and 120 of service's reading of the task schtasks prints, to its end and in the task
// schema's form alone, and by the exit code alone in Remove (install.go).
// 30667 is that 30074 and 593 of service's Move: its doc, what it asks and refuses, the switch of the file,
// the way back and the mark of a move cut short (move.go 497), the kind of a mount on macOS (mount_darwin.go
// 27, mount_other.go 6), and in the calls beside it the reload before the mark's removal in Restart and Stop
// (run.go 35), the seams (host.go 12), the questions' argv and the mark's removal (install.go 7, argv.go 6,
// enable.go 3).
// 30933 is that 30667 and 266 of service's OnDemand, a service that only its socket starts: the kind read
// from a plan's files, the end of one that started at login, and what Detail says of one that waits
// (demand.go 152); its argv and the UnitFileState it is enabled as (argv.go 27); the field, its refusals
// and its rendering (describe.go 30); PhaseWaiting and the docs of Start and Restart (run.go 24); and Install's, Enable's, Plan's and Move's
// part in it (install.go 14, enable.go 14, plan.go 4, move.go 1).
// 30965 is that 30933 and 32 of service's Install of a changed plist on macOS, which boots the label out
// before it writes, and the way back to the old plist and its service (install.go).
// 30971 is that 30965 and 6 of the same Install whose context ended in the bootstrap (install.go).
// 31003 is that 30971 and 32 of an Install on Linux that keeps the file of a socket unit taken out of the
// plan until the service is stopped (install.go).
// 31027 is that 31003 and 24 of the same Install on macOS that asks launchd whether it took a plist whose
// bootstrap failed, before the old one is put back (install.go).
// 31293 is that 31027 and 266 of proc's SelfAndChildren: its doc and the family it keeps (table.go 44); on
// macOS the children's pids and each one's struct proc_bsdinfo (libc_darwin.go 66) and the Procs made of
// them (table_darwin.go 76); on Windows the walk that opens the family alone and leaves out an older
// process and one whose own handle names another parent (table_windows.go 71); and its part on Linux and elsewhere (table_linux.go 6, table_other.go 3).
const Ceiling = 31293

// Count is the module's size in its two parts: testenv, and the runtime packages, which are every
// other package Size counts (today proc, sandbox with cmd/netblock, service, load, memory, keep,
// awake, kernel and screen).
// testenv left the module, so its part is 0 unless a folder of that name comes back. Ceiling holds
// the total alone.
type Count struct {
	Runtime int
	Testenv int
}

// Total is the lines of both parts, the figure Ceiling holds.
func (c Count) Total() int { return c.Runtime + c.Testenv }

// testenvDir is the folder whose lines Count gives as Testenv.
const testenvDir = "testenv"

// Size counts the non-test Go lines of the module's packages the way `wc -l` of their files
// does, one per newline: every .go file not named _test.go, outside internal/, testdata and
// any folder whose name starts with a dot. A file beneath testenv/ counts to Testenv, any other
// to Runtime.
func Size(fsys fs.FS) (Count, error) {
	var c Count
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipped(name) || nested(fsys, name) {
				return fs.SkipDir
			}
			return nil
		}
		if !source(name) {
			return nil
		}
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		n := bytes.Count(b, []byte("\n"))
		if strings.HasPrefix(name, testenvDir+"/") {
			c.Testenv += n
		} else {
			c.Runtime += n
		}
		return nil
	})
	return c, err
}

// nested says whether the folder name, a path from the module's root, holds a go.mod of its own: it is
// another module, as tools/gate is, and none of its lines are this module's.
func nested(fsys fs.FS, name string) bool {
	if name == "." {
		return false
	}
	_, err := fs.Stat(fsys, name+"/go.mod")
	return err == nil
}

// skipped says whether the folder name, a path from the module's root, holds no package of the
// module's surface: internal/, testdata, and a folder whose name starts with a dot.
func skipped(name string) bool {
	if name == "." {
		return false
	}
	base := name[strings.LastIndex(name, "/")+1:]
	return name == "internal" || base == "testdata" || strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_")
}

// source says whether the file name is a Go file a build of the package reads.
func source(name string) bool {
	base := name[strings.LastIndex(name, "/")+1:]
	return strings.HasSuffix(base, ".go") && !strings.HasSuffix(base, "_test.go") &&
		!strings.HasPrefix(base, ".") && !strings.HasPrefix(base, "_")
}
