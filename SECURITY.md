# Security

go-proc runs other programs and holds them to bounds: a deadline, an output cap, a process tree
killed whole, memory limits, a closed network. A way around one of those bounds is a security
problem, and we want to hear about it.

## Reporting a vulnerability

Please report it privately, through GitHub's private vulnerability reporting: open the
repository's **Security** tab and choose **Report a vulnerability**, or go straight to
<https://github.com/birdtable/go-proc/security/advisories/new>.

Please don't open a public issue or pull request for a vulnerability.

A helpful report says:

- the go-proc version (`go list -m github.com/birdtable/go-proc`), the Go version and the system;
- which package and call, what it should hold and what a program can reach instead;
- what the system, the caller or the program must have or do for it to happen.

We'll answer in the advisory, work on a fix there with you, and credit you when it's published,
if you'd like.

## Supported versions

go-proc is at v0, and fixes go into the latest minor version only.

| Version | Supported |
|---|---|
| latest minor (v0.x) | yes |
| older | no |

## What is not a vulnerability

Each package's docs say what it does not hold. For example, `proc` is a guard against accidents,
not a jail. These are documented, and not a vulnerability on their own:

- on Unix, a child that leaves its process group;
- on Windows, a process that a system service starts on a child's behalf (WMI, Task Scheduler);
- on Windows, a process of the tree that duplicates its job's handle from the caller, which keeps
  the job, and itself, alive after the caller exits, and lets it allow breakaway, clear
  kill-on-close or lift the job's limits;
- on Windows, a process of a run with `Cmd.AllowBreakaway` set that leaves the run's job by asking to,
  and so outlives the run, its timeout and the caller;
- on Windows, a process of a tree started with `Detached.AllowBreakaway` set that leaves the tree's
  job by asking to, and so is not reached by `Stop` or `Interrupt`, nor counted by `Usage` or `Pids`;
- on Windows, a process of a `Foreground` run with `Fore.AllowBreakaway` set that leaves the tree's job
  by asking to, and so outlives the run and the caller once its parent no longer runs in the tree, as
  read when the run ends.

If you find a way around a bound the docs say *is* held, that is one.
