# screen

`screen` says whether the screen of the machine's own console is locked, and whether a key or the
pointer was used within a time you name. It starts no program. The package's README has the quick
start; this page says what each answer rests on, and when it is `Unread`.

## Three answers

Each answer is `Yes`, `No` or `Unread`, by itself: one can be `Unread` while the other is not. An
`Unread` answer has an error that says why, and an answer that was read has none. `Unread` is never
given as "not locked" or "no input".

No account name, id or idle time leaves the package, in an answer or in an error. An idle time read
again and again records when a person is at work, so you name the time and get `Yes` or `No`.

## What each system gives

| System | `Locked` | `Input` |
|---|---|---|
| macOS | `CGSSessionScreenIsLocked` of the console's session, in the I/O Registry's `IOConsoleUsers` | `HIDIdleTime` of the registry's `IOHIDSystem` |
| Windows | `SessionFlags` of `WTSQuerySessionInformationW`'s `WTSSessionInfoEx` | `GetLastInputInfo` against the tick count |
| anything else | `Unread`: the error matches `errors.ErrUnsupported` | the same |

## macOS

Apple documents neither property, so a later macOS may make both answers `Unread`, or, in the one case
below, make a locked screen read `No`. The package calls IOKit and CoreFoundation with no cgo, and
opens them at the first `Read`. A macOS that lacks one of the functions makes both answers `Unread`,
and your program still starts.

The session that counts is the one on the console with its login done. With none there, as at the
login window, or with more than one, both answers are `Unread`. Any process can read the registry,
so over ssh you get the answer about the machine's own screen.

`Locked` is `Unread` when `CGSSessionScreenIsLocked` is there and is no boolean. macOS may leave the
key out while the screen is unlocked. So where it is absent, the registry's `IOConsoleLocked` is read
too, and `Locked` is `No` only if that is false. If it is true, missing or no boolean, `Locked` is
`Unread`. Apple's published kernel source works `IOConsoleLocked` out from the time the screen was
locked and from the login and sleep state, not from the absent key. It is never an answer by itself.

That check has a limit. A macOS that renames both `CGSSessionScreenIsLocked` and the session's
`CGSSessionScreenLockedTime`, which holds the time the flag is worked out from, is not caught: a
locked screen would then read `No`.

`Input` is `Unread` when `HIDIdleTime` is missing, is no number, or is 0. The system gives 0 also
while its event system is not open, so 0 does not say that a key was just pressed.

It isn't known whether `HIDIdleTime` starts again at each key and each move of the pointer, or only
now and then. `No` for a few seconds is less sure than `No` for a minute.

## Windows

A session can ask only about itself: `GetLastInputInfo` answers for the caller's own session alone.
A caller in another session than the console's gets `Unread` for both. That is so for a service,
which runs in session 0, and for a remote desktop session.

`Locked` is `Unread` when Windows gives the lock state as unknown.

`GetLastInputInfo` counts in steps of 10 to 16 milliseconds, in 32 bits that start again at 0 after
49.7 days. A last input that seems more than 24.8 days old can't be told from one stamped ahead of
now, as `SendInput` lets a program do, so `Input` is `Unread` then. It is `Unread` too when Windows
has noted no input yet.

## Input your own program sends

Keys and clicks a program sends may count as input. Microsoft says so of `SendInput`. For macOS
nothing was found that says either way. A program that types and then asks may be told of its own keys.
