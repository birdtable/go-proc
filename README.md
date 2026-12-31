<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/mark/go-proc-banner-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/mark/go-proc-banner-light.svg">
    <img src="docs/mark/go-proc-banner-light.svg" width="300" alt="go-proc">
  </picture>
</p>

# go-proc

Run other programs from Go, with hard bounds and nothing left behind.

[![Latest Release](https://img.shields.io/github/v/release/birdtable/go-proc)](https://github.com/birdtable/go-proc/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/birdtable/go-proc.svg)](https://pkg.go.dev/github.com/birdtable/go-proc)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

## Features

- The whole tree ends with the run. The program and every process it started are killed together
  when the run ends, by its timeout, its output cap, your context or its own exit, across process
  groups and sessions. `Result.Left` tells you when the program left something running. It's a
  guard against accidents, not a jail: [docs/proc.md](docs/proc.md) says what a kill can't reach.
  On Windows, `Cmd.AllowBreakaway` lets a process that asks leave the run and outlive it, and
  `Detached.AllowBreakaway` lets one leave a detached tree, where `Stop` no longer reaches it, and
  `Fore.AllowBreakaway` lets one leave a `Foreground` run and outlive it; each is off unless you set it.
- Bounds you can't forget. `Timeout` and `MaxOutput` are required, and where a system can't hold
  what you ask, you get an error before anything starts, never quietly less.
- A bare environment, no shell and no `PATH` lookup. A child can get a fresh home of its own and
  keep its cache folder between runs.
- A memory cap on the whole tree, in a cgroup on Linux and a Job Object on Windows, and the peak
  the run reached.
- `sandbox` runs a program with the network closed and its files held to a few folders, on Linux
  and macOS, from Go or as the `netblock` command.
- `service` takes one description of a program and installs it as a systemd unit, a launchd job or
  a scheduled task, through the system's own tool.
- `keep` keeps one child running for each item of a list, and ends it when its item leaves.
- `awake` keeps the machine from idle sleep while a process runs, with the system's own hold.
- `kernel` reads the running kernel's release and version, and says whether you run under WSL.
- `screen` says whether the screen is locked, and whether a key or the pointer was used within a time
  you name, on macOS and Windows.
- `proc.WatchExits` tells you when a process you name exits, not only your own children, by the
  system's own notice and with no polling, and says so when the pid now names another process.

## Install

```sh
go get github.com/birdtable/go-proc
```

You need Go 1.27.4 or later.

## Quick start

Run `go version` for at most 30 seconds, keep at most 64 KiB of each stream, and give it a bare
environment:

```go
import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// Run a program with a deadline, a cap on what it may print and a bare environment. Run looks
// nothing up in PATH, so the caller finds the program first, here the go command.
func ExampleRun() {
	gocmd, err := exec.LookPath("go")
	if err != nil {
		fmt.Println(err)
		return
	}
	res, err := proc.Run(context.Background(), proc.Cmd{
		Path:      gocmd,
		Args:      []string{"version"},
		Timeout:   30 * time.Second,
		MaxOutput: 64 << 10,
		Drain:     2 * time.Second,
		Env:       proc.Bare(),
	})
	if ended, ok := errors.AsType[proc.Ended](err); ok {
		fmt.Println("the run was ended:", ended.Why)
		return
	}
	if err != nil {
		fmt.Println(err)
		return
	}
	fields := strings.Fields(string(res.Stdout))
	fmt.Println(res.Code, strings.Join(fields[:min(2, len(fields))], " "))
	// Output: 0 go version
}
```

A program's own exit, whatever its code, is no error. When the run is ended early, the error is a
`proc.Ended` that says why: `deadline`, `cap`, `cancelled`, `escaped`, `unkillable` or `limit`.

### Keep a worker running for each item

```go
ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
defer cancel()
worker := "/usr/local/bin/worker" // your program, by its full path

err := keep.Keep(ctx, keep.Set[string]{
	Items: func() ([]keep.Item[string], error) { // read again every Every
		return []keep.Item[string]{{Key: "web", Value: "8080"}, {Key: "jobs", Value: "4"}}, nil
	},
	Every: 5 * time.Second,
	Again: time.Second, // the pause before an ended worker runs again
	Cmd: func(it keep.Item[string]) proc.Cmd {
		return proc.Cmd{Path: worker, Args: []string{it.Key, it.Value}, Env: proc.Bare(),
			Timeout: 24 * time.Hour, MaxOutput: 1 << 20, Grace: 10 * time.Second}
	},
	Ended: func(key string, err error) { fmt.Println(key, "ended:", err) },
})
fmt.Println(err)
```

### Install a service on Linux, macOS or Windows

```go
ctx := context.Background()
tools := map[string]string{"systemctl": "/usr/bin/systemctl", "launchctl": "/bin/launchctl",
	"schtasks": `C:\Windows\System32\schtasks.exe`} // proc looks nothing up in PATH
run := func(ctx context.Context, argv []string) ([]byte, int, error) { // a service.Runner
	res, err := proc.Run(ctx, proc.Cmd{Path: tools[argv[0]], Args: argv[1:], Timeout: time.Minute,
		MaxOutput: 1 << 20, Env: proc.Bare("XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS")})
	if err != nil {
		return res.Stdout, res.Code, fmt.Errorf("%s: %w", argv[0], err)
	}
	return res.Stdout, res.Code, nil
}

p, err := service.Description{
	Name:    "app",
	Argv:    []string{"/usr/local/bin/app", "serve"},
	Restart: service.RestartOnFailure, // on Windows, only when it could not be started
}.Plan() // a systemd unit, a launchd plist or a scheduled task: this system's
if err != nil {
	fmt.Println(err)
	return
}
if err := service.Install(ctx, p, run); err != nil {
	fmt.Println(err)
	return
}
st, err := service.Query(ctx, p, run)
fmt.Println(st.Installed, st.Enabled, err)
fmt.Println(service.Remove(ctx, p, run))
```

### Run a tool with the network closed

```sh
CGO_ENABLED=0 go install github.com/birdtable/go-proc/sandbox/cmd/netblock@latest
netblock -- /usr/bin/make lint
netblock --read-write /work --read-only /usr -- /usr/bin/make lint
```

## Packages

| Package | What it does |
|---|---|
| [`proc`](https://pkg.go.dev/github.com/birdtable/go-proc/proc) | Runs a program with a deadline, an output cap and a bare environment, in a tree killed whole when it ends. Also detached trees, foreground runs, memory limits, every process's command line, and whether your process runs as root or elevated. Built on [`golang.org/x/sys`](https://pkg.go.dev/golang.org/x/sys) and [`golang.org/x/term`](https://pkg.go.dev/golang.org/x/term). |
| [`keep`](https://pkg.go.dev/github.com/birdtable/go-proc/keep) | Keeps one child running through `proc` for each item of a list it reads again and again. |
| [`awake`](https://pkg.go.dev/github.com/birdtable/go-proc/awake) | Keeps the machine from idle sleep while a process runs: `caffeinate` on macOS and `systemd-inhibit` on Linux, run through `proc`, and a power request on Windows. |
| [`service`](https://pkg.go.dev/github.com/birdtable/go-proc/service) | Installs, starts, queries and removes one service or timer, the user's or the computer's, and sets whether it starts at login. Built on [`go-systemd`](https://github.com/coreos/go-systemd)'s `unit` package. |
| [`sandbox`](https://pkg.go.dev/github.com/birdtable/go-proc/sandbox) | Runs a program with the network closed and its files held to folders, by Landlock and seccomp on Linux and `sandbox-exec` on macOS. |
| [`sandbox/cmd/netblock`](https://pkg.go.dev/github.com/birdtable/go-proc/sandbox/cmd/netblock) | `sandbox` as a command. |
| [`load`](https://pkg.go.dev/github.com/birdtable/go-proc/load) | The load average and the CPUs online, or `ErrNoAverage` where the system keeps none, and on Windows how many CPUs are busy. Built on [`gopsutil`](https://github.com/shirou/gopsutil) on Linux. |
| [`memory`](https://pkg.go.dev/github.com/birdtable/go-proc/memory) | The machine's memory, swap, memory pressure and boot time. Built on [`procfs`](https://github.com/prometheus/procfs) on Linux. |
| [`kernel`](https://pkg.go.dev/github.com/birdtable/go-proc/kernel) | The running kernel's release and version, by `uname` on Unix and `RtlGetVersion` on Windows, and whether you run under WSL. |
| [`screen`](https://pkg.go.dev/github.com/birdtable/go-proc/screen) | Whether the screen is locked, and whether a key or the pointer was used within a time you name, by the I/O Registry on macOS and the session's own calls on Windows. |

A figure a system doesn't give is left unset, never a zero. go-proc's own tests use
[go-testkit](https://github.com/birdtable/go-testkit), which your program doesn't link.

### Names that say less than they do

- `proc.Bare()` isn't empty: it keeps `PATH`, `LANG` and the home variables, and the names you pass.
- `proc.Holds(cmd)` is a dry run. It returns the error `Run` would give `cmd`, without starting anything.
- `proc.Stop` kills at once. `proc.Interrupt` is the one that asks a tree to stop.
- `Result.Left` is about processes, not output: the program exited while its tree still held one.
- `sandbox.Run` doesn't return when it works. It sets the block on your process and execs the
  program, so call it from a small `main` of its own, or use `netblock`.
- `service.Plan` isn't a dry run. It's the unit's name and files, which `Install` writes.
- `keep.Set` isn't a set. It's the list, how often to read it, and how to run each child.
- `awake.Hold` keeps the machine from idle sleep only. A closed lid, or a sleep the user asks for,
  still sleeps.

## Platforms

Tested in CI on Linux (amd64), macOS (arm64) and Windows (amd64) on a pull request once a
maintainer asks for the full run, and daily on main on those three and on Linux and Windows on
arm64 and macOS on amd64. Built on Solaris, illumos and AIX.

Where a system can't hold what you ask, you get an error before anything starts. A run this
system can't make wraps `proc.ErrRefused`, as does one whose program can't be started, which matches
`proc.ErrNotStarted` too where the cause is the program's own, and a call it has no way to make wraps
`errors.ErrUnsupported`. In short:

- Linux has the most. `Limits.TreeMemory` needs a cgroup that systemd delegated to you, and
  `sandbox` needs Linux 6.12 from 6.12.24 on, 6.13.12, 6.14 from 6.14.3 on, or 6.15 or later. A
  distribution may carry [the fix that decides it](docs/sandbox.md#which-linux-kernels) under a
  lower number. All of `sandbox` but `sandbox.RunSignals`, which works on any architecture, needs
  amd64 or arm64. `awake` needs systemd as the init. `Detached.LeaveUnitBy`, for a tree that
  outlives the systemd unit it's started in, changes nothing without systemd or on another system.
  Below a `/proc` mounted with `hidepid`, `proc.Table` leaves out another user's processes and
  `proc.WatchExits` reports them as gone, with `proc.ErrNoProcess`.
- macOS has no tree memory cap, process limit or `Cmd.File`.
- Windows has the tree memory cap but no `sandbox`, and a grace before the kill only for a run
  with `Terminal` and a console. `load.Busy` works on Windows only. `proc.NarrowUmask` does nothing
  there, as Windows has no umask, and `proc.NarrowUmaskBy` and `proc.Replace` are refused.
- `proc.SwitchesOf`, a process's context switches: Linux gives voluntary, involuntary and their
  total, for the calling process its own totals, threads that ended included, and for another
  summed over its living threads. macOS gives the total alone, threads that ended included, and
  Windows the total alone, of its living threads. Where ended threads are included a later read
  never gives less; elsewhere it can. A figure a system doesn't give is marked unread, never 0.
- `proc.ThreadsOf`, the same thread by thread, works on Linux alone. macOS and Windows refuse it.
- FreeBSD and the other Unix systems, which CI doesn't build, run `proc.Run`, `keep` and `kernel`, without
  detached trees, `sandbox`, `service`, `load`, `memory` or `awake`.
- `screen` works on macOS and Windows alone. Elsewhere both its answers are `Unread`, with the reason.

[docs/proc.md](docs/proc.md) has the full table for each system, and what a kill can't reach.

## Compared with

- **[`os/exec`](https://pkg.go.dev/os/exec)**: kills only the program you started, and keeps all
  it prints. Use it when you trust the program and it starts nothing of its own.
- [**`go-cmd/cmd`**](https://github.com/go-cmd/cmd): non-blocking runs with output streamed line
  by line, if you want to watch a command as it goes.
- [**`kardianos/service`**](https://github.com/kardianos/service): runs your own Go program as a
  service. go-proc's `service` installs any program, and you run the system's tool.
- [**`go-landlock`**](https://github.com/landlock-lsm/go-landlock): restricts your own process on
  Linux. `sandbox` runs another program behind Landlock and seccomp, adds macOS, and gives an error
  where the block can't be held.

## Status

go-proc is v0, so the API may still change between minor versions. Every change is listed in the
[CHANGELOG](CHANGELOG.md) and on the [releases page](https://github.com/birdtable/go-proc/releases).
[`api/contract.txt`](api/contract.txt) lists what your program can rely on, one promise a line,
each held by a test.

## Docs

- [API reference](https://pkg.go.dev/github.com/birdtable/go-proc)
- [proc on each system](docs/proc.md), [sandbox](docs/sandbox.md), [service](docs/service.md), [kernel](docs/kernel.md) and [screen](docs/screen.md) in depth
- Each package above but `proc` and `sandbox/cmd/netblock` has a README of its own, such as [keep's](keep/README.md).
- [Contributing](CONTRIBUTING.md), and the [issue forms](https://github.com/birdtable/go-proc/issues/new/choose) for a bug or a feature

## Security

Please don't report a vulnerability in a public issue. [SECURITY.md](SECURITY.md) says how to
report one privately.

## License

[Apache-2.0](LICENSE). See also [NOTICE](NOTICE).
