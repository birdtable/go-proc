# memory

Read the machine's memory, what is in use, swap, memory pressure and boot time, and never a zero
in place of a figure the system did not give.

[![Go Reference](https://pkg.go.dev/badge/github.com/birdtable/go-proc/memory.svg)](https://pkg.go.dev/github.com/birdtable/go-proc/memory)

`memory` gives you the machine's total memory, what is available without swapping, what is in
use as the system's own tools count it, the swap in use, the kernel's own memory pressure and
when the machine booted. It sets no threshold and maps no figure to a word. You decide what is
too little. It starts no program.

```
go get github.com/birdtable/go-proc/memory
```

```go
r, err := memory.Read()
if errors.Is(err, errors.ErrUnsupported) {
	return // this system is not read: wait as usual
}
if err != nil {
	return err
}
if r.Available != nil && *r.Available < 2<<30 {
	time.Sleep(time.Second) // short of memory: give it a moment
}
```

## What's inside

- `Read()`: a `Reading` with `Total`, `Available`, `InUse`, `SwapUsed`, `Pressure`, `Boot` and
  `Unread`, and on macOS the page counts `Free`, `Speculative`, `Inactive`, `Purgeable` and
  `External`, every size in bytes.
- `Pressure`: `Known`, then macOS's `Level` or Linux's `Some10` and `Full10`, as the kernel gives
  them.

A figure the system did not give is a nil `Available`, `InUse`, `SwapUsed` or page count, a
`Pressure` that is not `Known`, or a zero `Boot`, with a line in `Unread` that says why. A `Total`
that cannot be read is an error.

## Systems

- **Linux:** reads `/proc/meminfo`, `/proc/pressure/memory` and `/proc/stat` through
  prometheus/procfs, always under `/proc`. `InUse` is `MemTotal` less `MemAvailable`. `Pressure`
  is the pressure stall figures over ten seconds, where the kernel keeps them.
- **macOS:** reads `hw.memsize`, `vm.pagesize`, `vm.swapusage`,
  `kern.memorystatus_vm_pressure_level` and `kern.boottime` by sysctl, and one snapshot of the Mach
  host's VM statistics by libSystem's `host_statistics64`, with no cgo. Every page count is times
  the kernel's page size, `vm.pagesize`, not `hw.pagesize`, so a `darwin/amd64` build under
  Rosetta reads what a native one does.
  - `Available` is `Free` + `Purgeable` + `External` from that snapshot. The speculative pages
    are counted once, in `External`, where xnu counts them, so `Speculative` is given but not
    added again.
  - `Inactive` is given and counted in nothing else: its anonymous pages are reclaimed only by
    compressing or swapping them, so whether to count it is the caller's to decide.
  - `InUse` is Activity Monitor's Memory Used, the app, wired and compressed pages of the same
    snapshot. It is not `Total` less `Available`, as `Available` there counts the file-backed
    pages.
  - `Pressure` is the kernel's level: 1, 2 or 4.
- **Windows:** reads `GlobalMemoryStatusEx` for `Total`, `Available` and `InUse`, the page files'
  pages in use by `NtQuerySystemInformation` for `SwapUsed`, and `GetTickCount64` for `Boot`.
  Windows keeps no pressure level, so `Pressure` is never `Known` there, with its line in `Unread`.
- **Linux and Windows:** each page count is nil, with its line in `Unread`: `Available` there is
  already the kernel's own figure of what it can reclaim.
- **Everything else:** returns an error that matches `errors.ErrUnsupported`.

## Reference

Every exported name is documented at
[pkg.go.dev/github.com/birdtable/go-proc/memory](https://pkg.go.dev/github.com/birdtable/go-proc/memory).
