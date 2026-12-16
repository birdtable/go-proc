# awake

Keep the machine from sleeping while a process runs, and let it sleep once that process ends.

[![Go Reference](https://pkg.go.dev/badge/github.com/birdtable/go-proc/awake.svg)](https://pkg.go.dev/github.com/birdtable/go-proc/awake)

`awake.Hold` takes the system's own sleep hold for the life of a pid. The hold ends at the first of
three things: the process ends, you call `release`, or your `ctx` ends. It uses the standard
library, `proc` and, on Windows, `golang.org/x/sys/windows`.

```
go get github.com/birdtable/go-proc/awake
```

```go
release, err := awake.Hold(ctx, pid)
if err != nil {
	return err // errors.ErrUnsupported where the system has no hold here, or refuses it
}
defer func() {
	if err := release(); err != nil { // how the hold ended
		log.Printf("the sleep hold: %v", err)
	}
}()
```

Each system holds it its own way:

| System | The hold | Where it shows |
|---|---|---|
| macOS | `/usr/bin/caffeinate -i -w <pid>`, run through `proc` | `pmset -g assertions` |
| Linux | `/usr/bin/systemd-inhibit --what=sleep:idle --mode=block` over `/bin/sh`, which writes a line once the lock is held and then runs `/usr/bin/tail --pid=<pid>`, run through `proc` | `systemd-inhibit --list` |
| Windows | a power request, `PowerSetRequest(PowerRequestSystemRequired)`, cleared when a wait on the process's handle ends; no program runs | `powercfg /requests`, as an administrator |

What awake holds:

- The machine's idle sleep alone. A closed lid, or a sleep the user asks for, still sleeps.
- Each program by its fixed path. None is looked up in `PATH`, and a missing one is
  `errors.ErrUnsupported`, as is a Linux without systemd as its init and any other system.
- A hold the system refuses is `errors.ErrUnsupported` too, wrapping the system's own message, so
  one check covers both. On Linux, polkit by default refuses logind's block to an account with no
  active local session: a CI runner, an ssh login with no seat, or a user unit outside a session.
  There `Hold` returns once logind holds the lock, or with its refusal; elsewhere it returns at once.
- A pid below 1 or above `math.MaxInt32`, or one no process has, is refused with an error matching
  `proc.ErrNoProcess`, and nothing is held. On Windows a pid whose process has exited is one no
  process has, though Windows opens it while any handle of it is open. A `ctx` already ended is
  refused with its cause.
- `release` ends the hold whether or not the process has ended, and returns once it has ended: on
  macOS and Linux, once the helper's whole tree is gone. It gives nil when the hold ended as asked,
  and the helper's failure otherwise. A second call gives the same.

On macOS and Linux the helper follows the pid by its number, as `caffeinate` and `tail` do. On
Windows the hold follows the process the pid named when `Hold` opened it. A Windows power request
ends with your program; a macOS or Linux helper outlives it, until the pid ends.

`awake.OutlivesCaller` says which, for the system your program is built for: `true` on macOS and
Linux, `false` on Windows, and `false` on any other system, where `Hold` makes no hold at all. A
program that exits before the pid ends, without calling `release`, reads it and reports the
machine unheld where it is `false`.
