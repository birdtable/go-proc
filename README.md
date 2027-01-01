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

- **Nothing left behind:** a run's whole process tree ends when the run does.
- **Bounds you can't forget:** every run has a timeout and an output cap, and can have a memory cap.
- **A clean start:** a bare environment, no shell and no `PATH` lookup.
- **Detached trees** that outlive your program, and that any process can stop by id.
- **`sandbox`** runs a program with the network closed and its files held to a few folders.
- **`service`** installs any program as a systemd unit, a launchd job or a scheduled task.
- **`keep`** keeps one child running for each item of a list.

## Install

```sh
go get github.com/birdtable/go-proc
```

You need Go 1.27.4 or later.

## Quick start

Run `go version` with a deadline, an output cap and a bare environment:

```go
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
```

A program's own exit code is never an error. When a run is ended early, the error is a
`proc.Ended`, and its `Why` says the reason, such as `deadline` or `cap`.

More examples: [keep a worker running for each item](keep/README.md),
[install a service](service/README.md) and [run a tool with the network closed](sandbox/README.md).

## Packages

| Package | What it does |
|---|---|
| [`proc`](https://pkg.go.dev/github.com/birdtable/go-proc/proc) | Runs a program with a deadline, an output cap and a bare environment, in a tree killed whole when it ends. Also detached trees, foreground runs, memory limits, every process's command line, a notice when a process exits, and whether your process runs as root or elevated. Built on [`golang.org/x/sys`](https://pkg.go.dev/golang.org/x/sys) and [`golang.org/x/term`](https://pkg.go.dev/golang.org/x/term). |
| [`keep`](https://pkg.go.dev/github.com/birdtable/go-proc/keep) | Keeps one child running through `proc` for each item of a list it reads again and again. |
| [`awake`](https://pkg.go.dev/github.com/birdtable/go-proc/awake) | Keeps the machine from idle sleep while a process runs: `caffeinate` on macOS and `systemd-inhibit` on Linux, run through `proc`, and a power request on Windows. |
| [`service`](https://pkg.go.dev/github.com/birdtable/go-proc/service) | Installs, starts, moves, queries and removes one service or timer, the user's or the computer's, and sets whether it starts at login. Built on [`go-systemd`](https://github.com/coreos/go-systemd)'s `unit` package. |
| [`sandbox`](https://pkg.go.dev/github.com/birdtable/go-proc/sandbox) | Runs a program with the network closed and its files held to folders, by Landlock and seccomp on Linux and `sandbox-exec` on macOS. |
| [`sandbox/cmd/netblock`](https://pkg.go.dev/github.com/birdtable/go-proc/sandbox/cmd/netblock) | `sandbox` as a command. |
| [`load`](https://pkg.go.dev/github.com/birdtable/go-proc/load) | The load average and the CPUs online, or `ErrNoAverage` where the system keeps none, and on Windows how many CPUs are busy. Built on [`gopsutil`](https://github.com/shirou/gopsutil) on Linux. |
| [`memory`](https://pkg.go.dev/github.com/birdtable/go-proc/memory) | The machine's memory, swap, memory pressure and boot time. Built on [`procfs`](https://github.com/prometheus/procfs) on Linux. |
| [`kernel`](https://pkg.go.dev/github.com/birdtable/go-proc/kernel) | The running kernel's release and version, by `uname` on Unix and `RtlGetVersion` on Windows, and whether you run under WSL. |
| [`screen`](https://pkg.go.dev/github.com/birdtable/go-proc/screen) | Whether the screen is locked, and whether a key or the pointer was used within a time you name, by the I/O Registry on macOS and the session's own calls on Windows. |

A figure a system doesn't give is left unset, never a zero. go-proc's own tests use
[go-testkit](https://github.com/birdtable/go-testkit), which your program doesn't link.

## Platforms

Tested on Linux and Windows, on amd64 and arm64, and on macOS on arm64. It also builds
for macOS on amd64, Solaris, illumos and AIX, but the tests don't vouch for it there.

Where a system can't hold what you ask, you get an error before anything starts. What differs:

- **Linux:** `Limits.TreeMemory` needs a cgroup that systemd delegated to you. `awake` needs systemd.
  `sandbox` needs [Linux 6.15, or an older one with the fix](docs/sandbox.md#which-linux-kernels),
  and amd64 or arm64 for all but `RunSignals`.
- **macOS:** there's no `Limits.TreeMemory` and no `Cmd.File`.
- **Windows:** there's no `sandbox`, `Cmd.File`, `proc.Replace`, `proc.NarrowUmaskBy`, `service.Move` or
  `OnDemand` service. A grace before the kill needs `Terminal` and a console.
- **On one system alone:** `Limits.Processes` and `load.Busy` on Windows, `proc.ThreadsOf` on Linux.
- **`screen`** works on macOS and Windows.
- **FreeBSD and other Unix systems** have `proc.Run`, `keep` and `kernel`, but no detached trees,
  `sandbox`, `service`, `load`, `memory` or `awake`.

go-proc is a guard against accidents, not a jail. [docs/proc.md](docs/proc.md) says what a kill can't
reach, and has the full table for each system.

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
