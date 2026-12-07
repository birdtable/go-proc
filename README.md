<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/mark/go-proc-banner-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/mark/go-proc-banner-light.svg">
    <img src="docs/mark/go-proc-banner-light.svg" width="300" alt="The go-proc mark, a process tree, its root in coral, then birdtable's coral bird in flight and the name.">
  </picture>
</p>

# go-proc

Run other programs from Go, with hard bounds and nothing left behind.

[![Latest Release](https://img.shields.io/github/v/release/birdtable/go-proc)](https://github.com/birdtable/go-proc/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/birdtable/go-proc.svg)](https://pkg.go.dev/github.com/birdtable/go-proc)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

go-proc starts a child program with a deadline, a cap on its output and an environment of only
what you give it. The child runs in a process tree that is killed whole when the run ends, so
nothing it started lingers. It's for tools, build systems and test suites that run programs they
don't fully trust to behave.

## Install

```sh
go get github.com/birdtable/go-proc
```

go-proc needs Go 1.27 or later.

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

`Timeout` and `MaxOutput` are required: a `Cmd` without them is refused before anything starts.
`Run` never goes through a shell and never looks a name up in `PATH`, so you pass the program's
path. When the run is ended early, the error is a `proc.Ended` that says why: `deadline`, `cap`,
`cancelled`, `escaped`, `unkillable` or `limit`.

## What's inside

- [`proc`](https://pkg.go.dev/github.com/birdtable/go-proc/proc): run a program with a deadline,
  an output cap and a bare environment, in a process tree killed whole when it ends. A child can
  get a fresh home of its own, and keep its cache folder between runs while the rest is fresh.
- [`sandbox`](https://pkg.go.dev/github.com/birdtable/go-proc/sandbox): run a program with the
  network closed and its files held to a few folders, or from the command line with
  `sandbox/cmd/netblock`.
- [`service`](https://pkg.go.dev/github.com/birdtable/go-proc/service): install, remove and query
  one service or timer, the user's or the computer's, through the system's own tool.
- [`keep`](https://pkg.go.dev/github.com/birdtable/go-proc/keep): keep one child running through
  `proc` for each item of a list read again and again, each ended when its item leaves or changes,
  and run again after a pause. It refuses nothing by system: where `proc` holds a child no grace,
  as on Windows without `Terminal`, the child is run with none and ended at once.
- [`load`](https://pkg.go.dev/github.com/birdtable/go-proc/load): the system's load average, or
  `ErrNoAverage` where it keeps none, never a zero, and the machine's CPUs online.
- [`memory`](https://pkg.go.dev/github.com/birdtable/go-proc/memory): the machine's memory, swap,
  memory pressure and boot time, with a figure the system did not give left unset, never a zero.

Each package's doc says what it is built on, what it adds and what your program configures, and
each package but `proc` has a README with a short tour; `proc`'s is this page.

### Built on

go-proc's direct dependencies, as `go.mod` requires them:

- [go-testkit](https://github.com/birdtable/go-testkit): helpers for go-proc's own tests. No
  package of go-proc imports it, so a program links none of it.
- [go-landlock](https://github.com/landlock-lsm/go-landlock): `sandbox`'s Landlock rules on Linux.
- [gopsutil](https://github.com/shirou/gopsutil): `load`'s averages on Linux.
- [procfs](https://github.com/prometheus/procfs): `memory`'s figures on Linux.
- [go-systemd](https://github.com/coreos/go-systemd): `service`'s systemd unit, which a
  `Description`'s `Plan` writes through its `unit` package, on every system. Only that package is
  built, and it imports the standard library alone.
- [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys): the system calls of `proc`, `sandbox`,
  `service`, `load` and `memory`.
- [golang.org/x/term](https://pkg.go.dev/golang.org/x/term): `proc`'s check of whether `Stdin` is a
  terminal.

## A few more things `proc` does

- **Limits.** `Limits.TreeMemory` caps the memory of the whole tree, on Linux (in a cgroup systemd
  delegated) and on Windows. `Limits.Contained` also keeps a Linux tree from leaving that limit.
- **Peak memory.** `Cmd.ReadPeak` reports the most memory the run held.
- **Detached trees.** `proc.Start` starts a program in a tree that outlives the caller, and
  `proc.Interrupt` and `proc.Stop` ask it to stop and end it from any process.
- **Ending a whole tree.** `proc.EndTree` ends a program you started and every process it started,
  across process groups and sessions, and `proc.EndTreeID` does the same for a detached tree by its id.
- **Running in the foreground.** `proc.Foreground` runs a program with your own stdin, stdout and
  stderr, in a tree of its own that `Stop` and `EndTreeID` reach by the id it hands you, passes it the
  signals you name, and once it exits ends what it left behind: one SIGTERM and up to a minute
  (`DefaultLeft`), or the wait you set, or at once. On Unix the tree is not the terminal's foreground
  group, so a nil `Forward` passes it SIGINT, SIGQUIT, SIGHUP and SIGTERM, less any your process
  ignores (as under `nohup`), and the terminal's Ctrl+C or a hangup ends the tree with this process;
  an empty `Forward` passes it none.
- **Asking first.** `proc.Holds(cmd)` tells you whether this system would refuse a `Cmd`, without
  starting anything.

`proc` is a guard against accidents, not a jail. On Unix, `Run`'s kill (its `Timeout`, its context's
end) reaches every process descended from its program, across process groups and sessions, as read
when the kill fires, and so do `EndTree` and `EndTreeID` as read when they are called; `Stop` reaches
the tree's process group alone. A process that left the tree before that read, by a double fork
whose middle process had already exited, is reparented to init or a subreaper and not reached; on
Linux the run's cgroup, where there is one, still reaches it. On Windows a process that a system service starts on a child's behalf (WMI, Task
Scheduler) is not in the tree, and a process of the tree runs as your user, so it can duplicate the
job's handle: held open, the handle keeps the job, and that process, alive after your program
exits, and lets it allow breakaway, clear kill-on-close or lift the job's limits. A child is made in its job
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

## Systems

Tested, in CI on GitHub's hosted runners, on every pull request: Linux on amd64 (`ubuntu-latest`),
Windows on amd64 (`windows-latest`) and macOS on arm64 (`macos-latest`). Tested daily on main:
those three, and Linux and Windows on arm64 (`ubuntu-24.04-arm`, `windows-11-arm`) and macOS on
amd64 (`macos-26-intel`). Built, not vetted or tested: Solaris and illumos on amd64,
and AIX on ppc64. FreeBSD and the other Unix systems of the table below are not built in CI. For
v0.24.0, the full release checks (`task release`) ran on Linux, macOS and
Windows at the tagged commit, in CI (`.github/workflows/release-tier.yml`), and with them vet, the
tests with the race detector, and govulncheck. Two of the checks read less there. `namespace`,
which runs proc's tests in a user and pid namespace of their own, has nothing to run on macOS or
Windows, which have no pid namespace. On Linux, proc's `Contained` tests run in a cgroup that
systemd has not delegated, so they prove only the refusal; CI's `checks` job runs them in a
delegated one.

Where a system can't hold what you ask, go-proc refuses with an error, before anything starts, and
never quietly gives you less. What each system refuses, by name:

| System | `proc` | `sandbox` | `service` | `load` | `memory` |
|---|---|---|---|---|---|
| Linux | `Cmd.Disclaim`; `Limits.Processes`; `Limits.TreeMemory` where no cgroup is delegated to it; `Limits.Contained` to a root caller, without `nsdelegate`, or where its shim can't take a step; `Usage`, `Pids` and `JoinTree` | a kernel older than 6.12, a processor other than amd64 or arm64, or Landlock turned off or without its erratum 2 | nothing | a `/proc/loadavg` of fewer than three fields, or one it can't read when `sysinfo(2)` fails too | a `/proc/meminfo` it can't read or parse, or one with no `MemTotal` |
| macOS | `Limits.TreeMemory`, `Limits.Processes` and `Limits.Contained`; `Cmd.File`; `Cmd.Disclaim` where `responsibility_spawnattrs_setdisclaim` is missing, private Apple API that a macOS update can withdraw; `Usage`, `Pids` and `JoinTree` | a `sandbox-exec` that cannot start or set its profile | nothing | an unreadable `vm.loadavg` | an unreadable `hw.memsize` |
| Windows | `Cmd.Disclaim`; `Limits.Contained`; `Cmd.File`; `ChildrenCPU`; `Interrupt` of a live tree; `Fore`'s `Forward` and `Grace`; a `Grace` without `Terminal` and a console; a `Path` with a drive and no root, or a root and no drive; a file that is not an `.exe` or `.com`; `Stop`, `Interrupt`, `Usage` and `Pids` of a tree id another session gave, with `ErrOtherSession` | every run | a task that holds a `%` | every read | every read |
| FreeBSD and other Unix | as macOS, and `Cmd.Disclaim`, `Cmd.Memory`, `Start`, `Foreground`, `Stop`, `Interrupt`, `EndTree` and `EndTreeID`; `StartOf`, `Table` and `Footprint`; `Attach`, as the system gives no figure, wrapping `ErrRefused` and `errors.ErrUnsupported` | every run | every call | every read | every read |

A refused `Run` wraps `ErrRefused`, and a call this system has no way to make wraps
`errors.ErrUnsupported`; `sandbox`'s refusals match `ErrNoBlock`, `service`'s `ErrAbsent` (a
Windows task that holds a `%` matches `ErrPercent` instead, and neither of the others) and
`load`'s `ErrNoAverage`. On macOS, `Cmd.Memory` counts an app's XPC helpers by their responsible process, which `responsibility_get_pid_responsible_for_pid` gives, private Apple API too: where a macOS update withdraws it, `Memory.Responsible` is -1 and the set is the program and its descendants alone. The package docs say exactly what each
bound holds on each system.

How a program ended, `Result.End`, by system:

| System | `Result.End` |
|---|---|
| Linux, macOS and other Unix | an exit, with `Code`, or an end by a signal go-proc didn't send, with `Signal` naming it |
| Windows | an exit, with `Code`, or an exit code of 0xC0000000 and above, an NTSTATUS error such as an access violation, with `Status`; a program ended by `TerminateProcess` with a lower code reads as an exit with that code, as no library can tell the two apart, and so does an unhandled exception of warning severity, such as STATUS_BREAKPOINT (0x80000003) |
| every system | `EndNone` for a run go-proc refused or ended, its error saying why |

What the tree still held when `Result.Left` is true, `Result.Held`, by system:

| System | `Result.Held` |
|---|---|
| Windows | each process of the job that counted, with its pid, image and parent, and why: a console host that didn't end within the wait, a process that is no console host Windows started for the tree, or one entry for a read that failed; the images are the tree's own text, 4 KiB of them in all, and `HeldProcess.String` prints each one quoted |
| Linux, macOS and other Unix | nothing: `Held` is nil |

What `EndTree` and `EndTreeID` can't reach, by system, and so what `Foreground`'s end of what a
program left can't reach. Everywhere, that includes a process that left
the tree before their first read by a double fork whose middle process had already exited, and a
process that runs as another user:

| System | Out of reach |
|---|---|
| Linux | a process that left the tree after every ancestor of it in the tree had exited, so init or a subreaper took it, unless it shares a run's cgroup with a process the read found, since `cgroup.kill` ends that cgroup whole; a process that a `/proc` mounted with `hidepid` hides |
| macOS | a process that left the tree after every ancestor of it in the tree had exited, so launchd took it |
| Windows | a process a system service starts on the tree's behalf (WMI, Task Scheduler); a program with no console can't be sent a signal it can catch, so each process is ended at once and the grace isn't waited |

## Stability

v0: the API may change between minor versions. [`api/contract.txt`](api/contract.txt) lists what a
program may rely on, one promise a line, each held by a test.

## Contributing

Issues and pull requests are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) says how to run the tests.

## Reporting issues

Report a bug or ask for a feature through the [issue forms](https://github.com/birdtable/go-proc/issues/new/choose).
They are read as time allows, and no answer time is promised. A security problem is never an
issue: report it privately, as [SECURITY.md](SECURITY.md) says.

## Security

Please don't report a vulnerability in a public issue. [SECURITY.md](SECURITY.md) says how to
report one privately.

## License

[Apache-2.0](LICENSE). See also [NOTICE](NOTICE).
