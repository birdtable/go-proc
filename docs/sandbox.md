# sandbox: what it holds and what it does not

The reference for [`sandbox`](../sandbox). The package doc on
[pkg.go.dev](https://pkg.go.dev/github.com/birdtable/go-proc/sandbox) says how the block is set.

## What a caller may claim

On Linux with Landlock ABI 6 or later and the fix of its erratum 2
([which releases](#which-linux-kernels)), the program runs with the network closed, and with
RunHolding its files held to the named folders, the folders its loader and libraries load from and
the null device, proved by the probe before each run. On macOS the program runs under the system
sandbox with the network and signals to processes outside denied, and is not contained. Elsewhere
the program is not run. What RunSignals gives, which is less, is [below](#signals-alone). A caller
may not say a program is contained on macOS, nor that a file a process outside the block reads
later, a shell's profile or a git hook beneath a read-write folder, is protected.

With RunHolding the program itself is held to the folders, as a file like any other. Its real file,
where its path ends once each symbolic link on it is followed, must be beneath a folder the caller
named or its loader's own folder, and on macOS so must each link on the way and the program that
runs it, if any: a #! script's interpreter, or /bin/sh for a file with neither #! nor a program's
format. RunHolding and Check walk the path before anything is set and refuse a program the
folders do not hold with ErrUsage, naming the folder it would need; they never add that folder,
since it would widen the block. The other load folders RunHolding adds come from the program's own
bytes, its run path and the libraries it names, so they never count toward holding the program: a
bundled tool whose $ORIGIN run path, or a library it names by its full path, would put its own
folder among them is refused unless the caller names that folder.

On macOS a read-write folder grants what is beneath it, not the folder itself: a program behind the
block cannot remove, move, swap or make again a folder named in ReadWrite. There, only what is
granted by name is held in place, by its real path. A caller whose program makes its own output
folder again grants a folder above it. On macOS a read-only folder beneath a read-write one is
refused, however its letters are written.

On Linux and macOS a folder named through a link or a `..` that is beneath a read-write folder is
refused, on Linux the folder in `Folders.Probe` too: name it by its real path. On Linux a folder's
name that goes through more than 40 links is refused.

RunHolding sees one call alone. Before you name a folder whose path, or a link on it, goes through a
folder that an earlier call held read-write, see that the earlier program and all it started have
ended, then resolve the folder's real path again, see that it is the one you expect, and name the
folder by that real path. RunHolding holds its own program and what that starts, and nothing else,
and Run leaves the files open: the same goes for a folder that any other program you don't trust can
write.

On Linux, don't name a read-write folder beneath another read-write one: name the outer one alone,
which grants what is beneath it. On Linux folders are compared by the text of their real paths. Name
each folder by one spelling and one path: other letters on a file system that folds case, or a second
path through a bind mount, count as another folder.

On Linux, the block is what enforces the folders: a program behind RunHolding reads and runs only
beneath the caller's folders, its loader's folder, and the real folders of the libraries the load
search vouched for, each beneath a folder the caller named or a built-in folder of the loader
(glibc's, by the loader's real folder: in its architecture's lib folder, /lib/<multiarch>,
/usr/lib/<multiarch>, /lib and /usr/lib; in lib64, /lib64 and /usr/lib64; in lib, /lib and
/usr/lib; musl's /lib, /usr/local/lib and /usr/lib). A library anywhere else fails at load, with
nothing granted for it. The real folder of a library beneath a built-in folder, a private folder in
/usr/lib/<multiarch> among them, is added, and all beneath it, so the claim above stays bounded by
the folders the loader and libraries load from. A library whose folder is / or /usr itself is
refused.

Apart from that, RunHolding and Check with folders refuse up front, with ErrUsage before anything
is set and naming the file and its folder, a library outside the caller's folders and the loader's
built-in folders, as the search finds it. That covers each library the program needs, and each one a
library it loads needs, by its own needs and run path, by its full path, by a run path, or through
a link in a built-in folder, and judged by its real file, so a link to one is judged by where it leads:
a library in a read-write folder that names /elsewhere/liby.so is refused as the program would be.
A caller that means such a library names its folder, or one above it. To the search a shared
library is any ET_DYN file without DF_1_PIE, so any such file on a run path counts as one.

The search imitates two loaders' search orders, so it refuses up front what it finds, not every way
a loader can reach a file. Refused up front as well, with ErrUsage: a program or library naming a
library by an audit or filter tag (DT_AUDIT, DT_DEPAUDIT, DT_FILTER or DT_AUXILIARY), under musl
too, which reads none of them; and on glibc, a folder it searches whose glibc-hwcaps subfolder has a
real path beneath no built-in folder of the loader, and, while the loader is glibc 2.36 or older, a
folder it searches whose legacy subfolder, tls/ or a platform or hwcap subfolder glibc up to 2.36
looks in first, has a real path beneath none, for every hwcap name glibc knows for the machine, not
only its default mask's. Such a subfolder refuses only when it is a folder, or whether it is one
cannot be told, as glibc passes over a file of its name. The release is read from the line the loader's file
prints with --version; where that names none, as before glibc 2.33, the subfolder alone refuses
the folder, and the error says so. On glibc, a folder in the list that it cannot walk, a link
loop, a path past the kernel's length limit or a file, is passed over for the next, as glibc passes
it over. In a folder that is there, a path the kernel answers with an error other than not found
or permission denied, a link loop, a path past the kernel's length or a link through a file among
them, is refused: glibc ends that folder list there, and on not a folder glibc up to 2.38 does too,
where 2.39 goes on, so for 2.39 that refusal fails closed. glibc 2.38 and later ask whether the
folder is there with its closing slash, and up to 2.37 without, so a folder whose written path is
4,095 bytes is there for 2.37 and passed over by 2.38; the search asks as the loader's release does,
and as 2.37 does where the release cannot be told, which fails closed, as does the root, which
glibc up to 2.37 passes over and the search asks as itself. A file at that length is passed over
under every release, as glibc's stat finds no folder. On musl a path it
looks for that the kernel answers with an error other than not found, permission denied or not a
folder is refused, as musl stops the load there, and so is a name past the kernel's limit, which
musl passes over, failing closed. musl names a found library by the folder as written, a slash and
the name, and the search does too, so `$ORIGIN` in that library, and musl's 512-byte limit, read
the same name. A library found where a loader's search order differs from the search's in some
other way is not promised refused up front. Behind the block such a library loads only from the
folders above, and from anywhere else fails at load, with nothing granted for it.

The system sandbox holds every exec too, so the walk only says before the run what the kernel would
refuse after it. On Linux Landlock holds the exec of the real file. On macOS the profile denies
every exec but of a file beneath the folders and of /usr/bin/true, the dry run's program, which
reads nothing and exits 0, so a program behind the block starts no other program
outside them, a shell's command among them, and a link on the path swapped after the walk fails
closed, with the system sandbox's exit 71. There RunHolding reads a #! script's first line, with no
lookup, as the kernel reads it, to the first newline or #, and refuses a script whose interpreter
is outside the folders; a program env finds is held when env runs it. A file that may run, which
the kernel refuses with ENOEXEC and execvp runs with /bin/sh, is refused the same way unless /bin
is named: one with neither #! nor a program's format, a Mach-O file whose filetype is not
MH_EXECUTE, a library or an object, among them; a #! line with no end in its first 512 bytes, or
that names no interpreter; and a #! script whose interpreter is no Mach-O program, a script
itself or a plain file, as the kernel starts no other interpreter for a script. The kernel looks
that interpreter up under the system sandbox before it refuses it, so the interpreter must be
beneath the folders as well as /bin/sh, or the script is refused naming its folder. With /bin
named, such a file and a #!/bin/sh script run, but behind the block /bin/sh cannot read
/private/var/select/sh, the link that picks the shell it runs: it writes that error to the
program's standard error and runs its default shell. A file the caller may not run, which the
kernel refuses with EACCES before any shell or interpreter, is refused whatever its first line,
and so is a script whose interpreter the caller may not run, for which execvp runs no shell. The
kernel asks two things, and the refusal says which: the file's mode must have an execute bit, as
a file with none is refused whatever an ACL allows, and faccessat(2) with X_OK, by the effective
ids the exec runs with, must say yes, as the owner's bits decide for the owner, so a file of mode
0601 that the caller owns is refused.

## Which Linux kernels

Landlock ABI 6 came with Linux 6.12, and the fix of its erratum 2 later. The fix is in 6.12.24 and
later 6.12 releases, in 6.13.12, the last 6.13, in 6.14.3 and later 6.14 releases, and in every
release from 6.15 on. A kernel without it is taken for one with no block: its signal scope is
stricter than the block's, so a thread that restricts itself further cannot signal the others of its
process.

A distribution may carry the fix in a kernel of a lower number. So the block never goes by the
release: it asks the kernel for its Landlock ABI and for the errata it has fixed. Check and
CheckSignals ask the same, and set nothing.

## What the block does not close


  - On macOS launchd answers behind the profile: a process reaches it by its bootstrap port, so a
    program can start any loaded agent of the account, which runs outside the sandbox with the
    network open. Apple marks sandbox-exec deprecated, and macOS has no probe at run time: the dry
    run before each run shows only that the sandbox sets the profile. Check says so in its Block:
    ServiceManager is false there.
  - A file that a process outside the block runs later, such as a shell's profile or a git hook, is
    outside a network block on both systems. With no folder the block closes ways to the network,
    not writes; with folders, such a file can be written only beneath a read-write one.
  - Landlock does not hold a file's metadata (stat), and on both systems a descriptor open before
    the block, a standard stream among them, is read and written as before.
  - A folder on a file system whose files Landlock cannot match to the folder grants nothing: on
    Docker Desktop's share of the host's files (fakeowner) every file beneath a folder named there
    is refused. That fails closed.
  - A library the program needs that only /etc/ld.so.cache, /etc/ld.so.conf, musl's
    /etc/ld-musl-<arch>.path, LD_LIBRARY_PATH or a glibc-hwcaps subfolder finds is not found, and
    the program is refused with ErrUsage, whatever folder is named. One that LD_PRELOAD or LD_AUDIT
    names, or that a program opens by dlopen once it runs, is not looked for: its folder is the
    caller's to name. A hwcap subfolder that glibc up to 2.36 looks in once the caller widens its
    hwcap mask in the program's environment, by LD_HWCAP_MASK, or by GLIBC_TUNABLES with
    glibc.tune.hwcap_mask= from 2.26 to 2.28 or glibc.cpu.hwcap_mask= from 2.29, is judged as one
    of the default mask is: the search judges every hwcap name glibc knows. On macOS name the
    program by its real path, since a link on the way to it outside the folders (/var, /tmp and
    /etc are links) cannot be followed, and RunHolding refuses it with ErrUsage; a library outside
    dyld's shared cache, and the folder of each program it starts, /bin for a shell, are the
    caller's to name.
  - On macOS a universal file is taken for a program by its header, and its slices are not read.
    The kernel runs the slice it grades best for the Mac, and one that is not MH_EXECUTE it
    refuses with ENOEXEC, which execvp runs with /bin/sh, so a universal library passes Check and
    fails after the exec with exit 71 while /bin is not named. Telling the slice is grading the
    CPU types as the kernel does, and refusing every universal file would turn away the programs
    that run. Nor is a script's interpreter that the caller may not read told apart: it is held
    as named, and the kernel, which needs no read to run it, may still refuse it, closed.
  - The block takes no user namespace and no mount namespace, so a program sees every file's real
    owner, and it scrubs no *_SOCK or *_HOST variable from the environment: a variable only names a
    socket, which the block refuses.

## Signals alone

RunSignals closes one thing: a signal from the program, or from anything it starts, to a process
outside the block is refused with EPERM, signal 0 among them. That holds for the caller's own
parent, and for a program behind another RunSignals beside it. The program signals what it starts,
one in a session of its own too. On Linux it is Landlock's signal scope, and on macOS the system
sandbox with the profile `(deny signal)(allow signal (target same-sandbox))`, the rest allowed. By
the kernels' source a kill(-1), or a signal to a group, reaches only the processes behind the block;
no test sends one.

The network, the files and the standard streams are as without the block, and a stream may be a
socket of any family. Each descriptor is handed on as a plain exec hands it on: one marked
close-on-exec stays behind, and any other reaches the program. A caller keeps a descriptor back by
marking it.

A caller may say that a wrong process number in the program ends nothing outside. A caller may not
say the program is contained:

  - launchd, systemd, a daemon and a terminal shared with a process outside stay open, and each can
    be asked to signal, or to start a program outside the block that does.
  - On Linux a setuid or setgid program behind the block runs without its privilege, since Landlock
    needs no_new_privs. On macOS one does not start behind any system sandbox, /bin/ps among them,
    and behind Run it did not before v0.44.0 either.
  - On macOS SIGIO and SIGURG, sent by the kernel for a descriptor whose owner F_SETOWN set, pass no
    check of the system sandbox. A process that sets no handler for them ignores both.
  - On Linux the kernel judges SIGIO by the process that called F_SETOWN, as it was then. So a
    descriptor whose owner the caller set before the block, and handed on, still signals that owner.
    A pidfd handed on is no way round: the kernel judges the process that sends by it.
  - On macOS a program the system sandbox cannot start is the sandbox's exit 71, after the exec, not
    an error from RunSignals. Apple marks sandbox-exec deprecated.

CheckSignals asks for what RunSignals uses and sets nothing. On Linux that is Landlock at ABI 6 or
later with erratum 2, on any architecture; Run's filter, temporary folder and probe are not needed.
On macOS it is the system sandbox's program. The profile is first tried in RunSignals' own dry run, so
a yes doesn't say that this macOS takes it: inside another sandbox, for one, CheckSignals can say yes
where RunSignals then refuses with ErrNoBlock, and the program is not run.

## A block inside another

On Linux RunSignals inside RunSignals is set, and is the narrower of the two: the inner program
signals nothing of the outer one's.

On macOS a system sandbox starts inside another only when both have the same profile, and then the
two are one block. Any other is refused by the dry run with ErrNoBlock, and the program is not run:

| Inner | Outer | On macOS |
|---|---|---|
| RunSignals | RunSignals | runs |
| Run | Run, both v0.44.0 or later, or both of one earlier version | runs |
| Run of v0.44.0 or later | Run of an earlier version | ErrNoBlock |
| Run of an earlier version | Run of v0.44.0 or later | refused by that version's own dry run, which v0.4.0 and later have |
| RunHolding of v0.47.0 | RunHolding of an earlier version | ErrNoBlock |
| RunHolding of an earlier version | RunHolding of v0.47.0 | refused by that version's own dry run, which v0.4.0 and later have |
| RunHolding of v0.48.0 | RunHolding of an earlier version | ErrNoBlock |
| RunHolding of an earlier version | RunHolding of v0.48.0 | refused by that version's own dry run, which v0.4.0 and later have |
| Run or RunHolding | RunSignals | ErrNoBlock |
| RunSignals | Run or RunHolding | ErrNoBlock |

The profile of Run and RunHolding changed in v0.44.0, which closed signals to processes outside
there. A program behind either that signalled one on macOS is refused from that version on. The
profile of RunHolding changed again in v0.47.0, where a read-write folder grants what is beneath it
and not the folder itself, and in v0.48.0, which grants the null device.

## What a local daemon can do

A network block alone stops a fetch, not a process that asks a local
daemon to act for it: a container daemon's socket, the user's D-Bus bus (which can start a process
outside the block), a tmux server, launchd. On Linux, from Landlock ABI 9 a Unix socket on a path
made outside is refused by Landlock (EACCES) and one the program makes itself answers; on ABI 6
to 8 the filter refuses connect, sendmsg, sendmmsg and sendto with an address on every socket
(EPERM), so a program that starts a Unix server and dials it, as a test of a server does, fails
behind the block, and a socket pair or a socket handed down as a standard stream can be read and
written but not passed out by SCM_RIGHTS. On macOS every mach-lookup is denied but
com.apple.system.opendirectoryd.libinfo, which answers user and group lookups and starts nothing
(on a Mac bound to LDAP or Active Directory the directory service answers a lookup from that
server, so a program can send it a name it chooses: a channel to one server, not a fetch).

## The probe on Linux

Before the ruleset, the block makes two Unix sockets on a path in a folder under
the temporary folder, or under `Folders.Probe` when RunHolding names one, a stream that listens and a datagram socket, reaches both (the control), and
after the filter is set reaches them again: each must meet the block's own refusal, EACCES from ABI
9 and EPERM below, or the run is refused, since a host's own refusals (a socket's mode, an AppArmor
rule) are EACCES too and would hide a block that does not hold. It also makes an AF_INET socket,
which must be refused with the filter's EPERM on every ABI. With folders the probe's folder holds a
file as well, read and written before the ruleset and refused behind it. Behind that ruleset the folder
could not be removed, so RunHolding first opens the two sockets' names and the file's (`O_PATH`), removes
the folder, and makes each reach a new open or connect through `/proc/self/fd`. Landlock judges it by the
folders the file was made in, removed or not. A file system that can't remove an open file, NFS for one,
is refused with ErrNoBlock, naming `Folders.Probe`: name a folder on another there, or in TMPDIR. Check
makes no folder, so it doesn't say so. If the temporary folder is
beneath a folder the block grants, the run is refused, since the probe's refusal could not be
shown: name a folder outside them in `Folders.Probe`, or in TMPDIR. A `Folders.Probe` beneath them
is ErrUsage before anything is set.

A Unix socket's path (`sun_path`) holds at most 107 bytes on Linux, and the probe adds up to 22 to
the folder it is made under: `/netblock-`, up to ten random digits, and `/s`. So a folder whose real
path is 86 bytes or more is refused with ErrNoBlock, by Run, RunHolding and Check alike, and the
error names the folder and the length it could reach, never the kernel's bare EINVAL. Name a
shorter folder in `Folders.Probe`, or in TMPDIR for Run.

RunHolding also needs /proc mounted on Linux: without /proc/self/fd the run is refused with
ErrNoBlock, and Check with folders says so first. It needs the null device as well, as the next
section says.

## The null device

Behind RunHolding a program may read and write one file beneath no folder: the null device,
/dev/null. A program that throws its output away, or starts a child with no input named, needs it, and
it keeps nothing that is written to it. There is no switch for it.

  - On Linux it has two Landlock rights, to read a file and to write one. A shell's `> /dev/null` needs no
    more: an open that cuts a device to nothing does not ask for the right to truncate. An ioctl on it
    is refused unless /dev is held read-write, so a program that asks whether it is a terminal gets
    EACCES, where it gets ENOTTY with no block.
  - On macOS the profile gives three rights on it: to read its data, to write its data and to read its
    metadata, without which macOS 27.2 refuses an open to write alone. Its mode and its owner cannot be
    changed, nor can it be removed, unless /dev is held read-write and the account may.
  - No other device comes with it, /dev/zero among them, nor the list of /dev, nor a file named null in
    another folder.
  - This widens the block by that one device: a caller that holds /dev or / read-only has one file
    beneath it that the program can write.
  - On Linux the block opens /dev/null following no link, and grants what it opened only if that is the
    null device, the character device 1:3. On macOS a profile names a path, not an opened file, so the
    block asks by lstat, before the dry run, that /dev/null is the character device 3:2 and no link, and
    grants that name. After that only root can put something else there.
  - Where it is missing, or a file, a link or another device is in its
    place, as in a container with a /dev of its own, the run is refused with ErrNoBlock naming it, and
    Check with folders says so first. Run, RunSignals and Check with no folder do not ask.
