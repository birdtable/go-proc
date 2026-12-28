# sandbox

Run a program with the network closed, and its files held to folders if you like.

[![Go Reference](https://pkg.go.dev/badge/github.com/birdtable/go-proc/sandbox.svg)](https://pkg.go.dev/github.com/birdtable/go-proc/sandbox)

`sandbox` uses what the system gives: Landlock, never in its best-effort mode, and seccomp on
Linux, and the system sandbox, `sandbox-exec`, on macOS. It adds one block, the network closed and
files held to a few folders, set whole or refused where the system gives nothing. It never runs a
program with a weaker block than you asked for. You name the program, and for `RunHolding` the
folders it may use. Use it to run a tool you do not fully trust, such as a build or a test, without
letting it reach the network. On Linux, the block lets the program load a library only from the
folders you named, its loader's folder and the folders of the libraries the load search vouched
for; a library anywhere else fails at load, with nothing granted. Up front, a library the search
finds, by its full path, by a run path, or through a link in a built-in folder, whose real folder is
beneath neither a folder you named nor a built-in folder of its loader, is refused before anything
is set: name that folder if you mean it. A library the loader reaches another way is not promised
refused up front: it loads only from the folders the block grants, and from anywhere else fails at
load. [docs/sandbox.md](../docs/sandbox.md) says how each library is judged, and which ways
those are.

```
go get github.com/birdtable/go-proc/sandbox
CGO_ENABLED=0 go install github.com/birdtable/go-proc/sandbox/cmd/netblock@latest
```

From the command line:

```
netblock -- /usr/bin/make lint
netblock --read-write /work --read-only /usr -- /usr/bin/make lint
```

From Go. `Run` and `RunHolding` replace the process they are called in, so call them in a child you
start for the purpose:

```go
err := sandbox.Run("/usr/bin/make", []string{"lint"}, environ)
switch {
case errors.Is(err, sandbox.ErrUsage): // the program was not named by its absolute path
case errors.Is(err, sandbox.ErrNoBlock): // no block here: the program was not run
default: // the block was set, and the program could not start
}
```

To keep a program from signalling anything but what it starts, and close nothing else, as for a test
suite that ends processes by number:

```go
err := sandbox.RunSignals("/usr/bin/make", []string{"test"}, environ)
```

Ask first, with no side effects:

```go
block, err := sandbox.Check(sandbox.Folders{}, "/usr/bin/make")
```

If you check every program you start before you run it, check the block's own programs too.
`Programs` lists them: on macOS `/usr/bin/sandbox-exec` and `/usr/bin/true`, and on every other
system none. With go-files' `trust`, for example:

```go
for _, p := range sandbox.Programs() {
	if _, err := trust.Path(p, trust.Program, who); err != nil {
		return err // a program the block starts sits below a folder you don't trust
	}
}
```

## What's inside

- `Run(path, args, environ)`: set the block on this process and exec the program. Files stay open.
- `RunHolding(folders, path, args, environ)`: the same, and every file outside the folders is
  denied, reads included. The program's loader and libraries are added read-only for you.
  `/dev/null` is open too, to read and write.
- `RunSignals(path, args, environ)`: a block of signals alone. The program and what it starts signal
  each other and no process outside. The network, the files, the streams and every descriptor are as
  without it.
- `Check(folders, path)`: would the block be set here, and which `Block` is it? Sets nothing.
- `CheckSignals()`: the same for `RunSignals`. It asks only for what `RunSignals` uses.
- `Programs()`: the system's own programs the block starts here, by absolute path, so you can
  check them before a run. On macOS: `/usr/bin/sandbox-exec` and `/usr/bin/true`. Elsewhere: none.
- `Block`: what the block closes (`Network`, `Daemons`, `Terminal`, `Signals`, `ServiceManager`).
  Decide by these fields, never by the system's name.
- `ErrNoBlock`, `ErrNoSystem`, `ErrUsage`: no block could be set (it matches `errors.ErrUnsupported`),
  this system gives none at all, and a program or folder the block does not take.
- [`cmd/netblock`](cmd/netblock): the same as a command. It exits 2 for a command line it does not
  take, 5 for a block it could not set, and 1 for a program that could not start behind a block.

## Systems

- **Linux 6.12 from 6.12.24 on, 6.13.12, 6.14 from 6.14.3 on, and 6.15 or later (amd64, arm64):**
  no privilege and no namespace. Landlock ABI 6 or later with erratum 2, which a distribution may
  carry [under a lower number](../docs/sandbox.md#which-linux-kernels), a seccomp filter, and a
  probe before every run that proves the block holds. If any step is missing, the program is not
  run. `RunHolding` also needs `/proc` and a real
  `/dev/null`. `RunSignals` needs Landlock alone, on any
  architecture, and has no probe.
- **macOS:** the system sandbox, `sandbox-exec`, with a profile that denies the network and signals
  to processes outside, or for `RunSignals` those signals alone. `RunHolding` also needs a real
  `/dev/null`.
- **Windows, FreeBSD and anything else:** no block, so the program is not run (`ErrNoSystem`).

## What it does not hold

Know these before you rely on it.

- **macOS is not containment.** launchd answers behind the profile, so a program can start a loaded
  agent of the account, which runs outside the sandbox with the network open. Apple marks
  `sandbox-exec` deprecated, and there is no probe at run time. `Check` says so: `ServiceManager` is
  false there. A signal to a process outside is refused from v0.44.0 on; before it, it was open.
- **On macOS a read-write folder grants what is beneath it, not the folder itself.** The program
  cannot remove, move, swap or make again a folder you named. If it makes its output folder again,
  name a folder above it. A read-only folder beneath a read-write one is refused there, however its
  letters are written.
- **On Linux and macOS, name a folder by its real path.** One named through a link or a `..` that is
  beneath a read-write folder is refused, on Linux the folder in `Folders.Probe` too.
- **`RunHolding` sees one call alone.** Before you name a folder whose path, or a link on it, goes
  through a folder that an earlier call held read-write, see that the earlier program and all it
  started have ended, then resolve the folder's real path again, see that it is the one you expect,
  and name the folder by that real path. `RunHolding` holds its own program and what that starts, and
  nothing else, and `Run` leaves the files open: the same goes for a folder that any other program
  you don't trust can write.
- **On Linux, don't name a read-write folder beneath another read-write one:** name the outer one
  alone, which grants what is beneath it. On Linux folders are compared by the text of their real
  paths. Name each folder by one spelling and one path: other letters on a file system that folds
  case, or a second path through a bind mount, count as another folder.
- **`RunSignals` stops a wrong number, not an attacker.** launchd, systemd, a daemon and a shared
  terminal stay open, and each can be asked to signal for the program.
- **On macOS one block starts inside another only with the same profile.** `Run` inside `RunSignals`,
  or the reverse, is `ErrNoBlock`, and so is `Run` of v0.44.0 or later inside `Run` of an earlier
  version, and `RunHolding` of v0.47.0 or of v0.48.0 inside that of an earlier version.
  [docs/sandbox.md](../docs/sandbox.md#a-block-inside-another) has the table.
- **A file something outside the block runs later** (a shell profile, a git hook beneath a
  read-write folder) is not protected.
- **Linux does not hold a file's metadata** (`stat`), and a descriptor open before the block, a
  standard stream among them, is used as before.
- **On macOS, each folder above a held folder can be `lstat`ed**, by its literal name, so a program
  can resolve a path beneath its folders. It can't be listed or read, and nothing beside it can be
  `lstat`ed. A symbolic link above a folder's real path, such as `/var` or `/tmp`, is not given, so
  pass a path through one by its real path.
- **Libraries found only by `LD_LIBRARY_PATH` or `/etc/ld.so.cache`** are not found, and the
  program is refused whatever folders are named. Those named by `LD_PRELOAD` or opened by `dlopen`
  are not looked for: name their folders yourself. A hwcap subfolder that glibc up to 2.36 looks
  in once the program's environment widens its mask, by `LD_HWCAP_MASK`, or by `GLIBC_TUNABLES`
  with `glibc.tune.hwcap_mask=` from 2.26 to 2.28 or `glibc.cpu.hwcap_mask=` from 2.29, is
  judged as one of the default mask is: the search judges every hwcap name glibc knows.
- **The up-front refusal covers what the load search finds**, not every way a loader can reach a
  library. A program is refused with `ErrUsage` when it, or a library it loads, names a library by
  an audit or filter tag; under glibc when a folder the search looks in has a `glibc-hwcaps`
  subfolder beneath no built-in folder, or, up to glibc 2.36 or where the loader's release cannot
  be told, a `tls/`, platform or hwcap subfolder beneath none; and when the kernel answers a path
  looked for with an error such as a link loop, under glibc in a folder that is there. Each such
  subfolder refuses only when it is a folder, or whether it is one cannot be told: glibc passes over
  a file of its name. glibc passes over a folder it cannot walk, and so does the search. A folder whose written path is 4,095 bytes,
  at the kernel's length limit, is there for glibc up to 2.37 and passed over from 2.38, and the
  search asks as the loader's release does, and as 2.37 does where the release cannot be told; a
  file there is passed over under every release. A library found where a loader's search
  order differs from the search's some other way is not promised refused before the run. Behind
  the block such a library loads only from the folders the block grants, and from anywhere else
  fails at load.

Say what you can prove: on Linux, the program runs with the network closed and its files held to
the folders you named and the folders its loader and libraries load from. On macOS, it runs under
the system sandbox with the network and signals to processes outside denied, and is not contained.
[docs/sandbox.md](../docs/sandbox.md) has the full list, with the probe, the daemons it
closes and the folders it refuses.

## Reference

Every exported name is documented at
[pkg.go.dev/github.com/birdtable/go-proc/sandbox](https://pkg.go.dev/github.com/birdtable/go-proc/sandbox).
