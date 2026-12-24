# screen

Ask whether the machine's screen is locked, and whether a key or the pointer was used in the last
while, with no program started.

[![Go Reference](https://pkg.go.dev/badge/github.com/birdtable/go-proc/screen.svg)](https://pkg.go.dev/github.com/birdtable/go-proc/screen)

`screen` is for a program that wants the keyboard and pointer only while nobody is using them. Each
answer is `Yes`, `No` or `Unread`, and an `Unread` one comes with an error that says why. `Unread`
never means "not locked" or "no input".

```
go get github.com/birdtable/go-proc/screen
```

```go
r := screen.Read(5 * time.Minute)
if r.Locked == screen.No && r.Input == screen.No {
	// unlocked, and no key or pointer used for five minutes
}
if r.Locked == screen.Unread {
	log.Printf("can't tell whether the screen is locked: %v", r.LockedErr)
}
```

## What's inside

- `Read(within)`: a `Reading`. `Locked` is whether the screen is locked, and `Input` whether a key
  or the pointer was used `within` that time. `LockedErr` and `InputErr` say why one is `Unread`.
- `Answer`: `Unread`, the zero value, `No` and `Yes`.

It gives no idle time, account name or id, in an answer or in an error: how long ago the last input
was would tell when a person is at work.

## Systems

- **macOS:** two properties of the I/O Registry, `IOConsoleUsers` and `HIDIdleTime`, through IOKit
  with no cgo. Apple documents neither, so a later macOS may make both answers `Unread`. One that
  renames both of a session's lock keys is not caught, and a locked screen would then read `No`. The
  answer is about the machine's own screen, also over ssh.
- **Windows:** `WTSQuerySessionInformationW` and `GetLastInputInfo`. A session can ask only about
  itself, so a service or a remote desktop session gets `Unread` for both.
- **Anything else:** both are `Unread`, with an error that matches `errors.ErrUnsupported`.

Keys and clicks your own program sends may count as input. [docs/screen.md](../docs/screen.md) says
what each answer rests on.
