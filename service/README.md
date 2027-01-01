# service

Install, remove, query, start and restart one service or timer, the user's or the computer's,
through the system's own tool.

[![Go Reference](https://pkg.go.dev/badge/github.com/birdtable/go-proc/service.svg)](https://pkg.go.dev/github.com/birdtable/go-proc/service)

`service` drives `systemctl` on Linux, `launchctl` on macOS and `schtasks` on Windows, in the
user's scope (`User`, the default) or the computer's (`System`). You write the unit, the plist or
the task XML, or say the program once in a `Description` and let it write this system's.
`service` writes the files, runs the tool, asks again, and refuses what a tool would misread,
adding the checks those tools leave out, and reads only their machine answers, but on macOS, where
`Detail`, `Restart` and `Move` read the keys `launchctl print` prints, and `Install`, `Enable`, `Query`, `Move` and
`Detail` read launchd's list of disabled labels. It uses the standard
library, `github.com/coreos/go-systemd/v22/unit` on every system for the systemd unit a
`Description` writes, and `golang.org/x/sys` on Windows.

```
go get github.com/birdtable/go-proc/service
```

```go
dirs, err := service.Folders() // where this system's tool reads units from
if err != nil {
	return err
}
p := service.Plan{Name: "app.timer", Files: []service.File{
	{Path: dirs[0] + "/app.service", Body: serviceBody},
	{Path: dirs[0] + "/app.timer", Body: timerBody},
}}
if err := service.Install(ctx, p, run); err != nil { // files written, unit taken, then asked
	return err
}
st, err := service.Query(ctx, p, run) // st.Installed, st.Enabled, st.Active if st.ActiveKnown
err = service.Restart(ctx, p, run)    // program ended and run again
d, err := service.Detail(ctx, p, run) // d.Phase, d.PID; d.Reason is for showing only
err = service.Remove(ctx, p, run)     // unit dropped, files removed, then asked
```

`run` is your `Runner`: it runs the tool and returns what it printed, its exit code, and an error
only if it could not run. You choose the environment, the time limit and the logging, and a test
hands in a fake.

Or say the program once in a `Description`, and let `proc` run the tool. This installs the user's
service on Linux, macOS or Windows, asks about it and removes it:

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

## What's inside

- `HostManager()`, `Manager`: the manager every call drives here, `ManagerSystemd` on Linux,
  `ManagerLaunchd` on macOS, `ManagerTaskScheduler` on Windows, and `ManagerNone` elsewhere, so
  you branch on it, not on the system's name.
- `Manager.KeepsDisabled()`, `BootCommand()`, `Tool()`: whether a unit that `Disable` turned off stays
  installed, the command that starts a person's units at boot with nobody logged in, and the name of
  the program your `Runner` is given. They start and read nothing, so you can ask any manager's.
- `Manager.DefaultPATH()`: the `PATH` a unit gets when its description sets none, and whether the
  package knows it. It does for launchd alone, as a user's agent gets it; no daemon was looked at, and
  a Mac's administrator can change it. It starts and reads nothing.
- `Check(ctx, scope, run)`, `ErrNotRunning`: whether that manager runs here and answers for `User` or
  `System`, before you make a plan. nil is yes, `ErrNotRunning` is no and says why, and any other
  error is an answer that could not be read. Where the cause is known, the text says what to do about it.
  It needs no root or elevation and changes nothing.
- `Install`, `Remove`, `Query`: take, drop or report one unit. Installing twice leaves what once
  does, and removing what is not installed succeeds.
- `Enable`, `Disable`: set the unit to start at login, or at boot for a `System` plan, or not to.
  Neither starts or stops anything. `State.Enabled` says which is set.
- `Start`, `Stop`, `Restart`, `Detail`: run the unit now, end its program and keep the unit
  installed, end its program and run it again, or report whether it runs, its pid, its file
  and why its last run ended.
- `Move(ctx, from, to, run)`: have an installed service start its program from another place, as from a
  plain file to the one inside an app bundle, and back. The file is switched by one rename. What ran
  runs again from the new place, what was stopped stays stopped, and a service that isn't installed or
  enabled is left alone. A new file the system doesn't take is undone, and a `Move` cut short is
  finished by the same call. Linux and macOS only.
- `Plan`, `File`, `State`, `Runner`: the unit's name and files, what the tool answers, and how to run it.
  A `Plan` isn't a dry run: it's what `Install` writes.
- `Scope`, `User`, `System`: whose unit a plan is, the user's or the computer's. A `System` plan
  is installed, removed, enabled, disabled, started, stopped and restarted only by a caller running as root, or elevated on
  Windows, where reading one needs that too.
- `Description`, `Policy`: one program said once for every system, with its title (the text systemd
  and Task Scheduler show for it; launchd shows none), arguments, working folder, log, environment,
  restart policy and delay, account, and one socket the system listens
  on and hands it at its start (a Unix path, made 0600, or a TCP address; read with go-socket's
  `listen.Activated(Name)`). Its `Plan()` renders this system's unit, plist or task, and on Linux
  a `Name.socket` unit beside the service, installed, queried and removed with it. A second socket
  is refused, and on Windows any socket is. `Install` makes the log owner-only (0600).
- `Description.OnDemand`, `PhaseWaiting`: a service that only a connection to its socket starts, on Linux
  and macOS. No login, boot or `Install` runs its program. `Detail` reads `PhaseWaiting` while the system
  listens and no program runs. To turn it off for good, call `Disable` and then `Stop`; `Install` has it
  wait again.
- `Program(Plan)`: the program and its arguments read back from the unit or plist on disk, as
  systemd or launchd reads them. On Windows it matches `errors.ErrUnsupported`.
- `Stored(name, scope)`: the plan of a unit from what is on disk, when you hold no `Description` of
  it. `Query`, `Start`, `Stop` and `Remove` take it even when no file is there. `Install` and `Enable`
  then refuse it, and on Windows, where the package keeps no file, they always do. Before a call that
  changes the unit, look at `Files[0].Body`: when it is empty, the plan may name a unit that is not yours.
- `Units(ctx, prefix, scope, run)`: the names of the units that start with `prefix`, for `Stored`. An
  empty prefix is refused, as other programs' units are in the same place. On Linux it lists a socket
  unit with no service file too, which may be one in use, so remove only the names you know as your own.
- `Details`, `Phase`: what `Detail` reads. `Printed` says it was read from text for a person.
- `Folders()`, `SystemFolders()`: the folders a `User` or a `System` plan's files may be in.
  Nothing is written anywhere else.
- `Quote(goos, s)`: one argument as that system reads it back.
- `ErrUsage`, `ErrPercent`, `ErrNoLogin`, `ErrAbsent`: a plan refused before anything is written, a
  `%` in a Windows task, a plan that names nothing to start it at login, and a system with no tool.
  `ErrNoLogin` matches `ErrUsage`, and `ErrAbsent` matches `errors.ErrUnsupported`.
- `ErrOnDisabledList`: `Install` or `Enable` on macOS of a label someone disabled with `launchctl
  disable`. Nothing is written, what runs goes on, and the error holds the command that enables it.
- `ErrStillHeld`: `Install`, `Remove`, `Stop` or `Move` on macOS booted a label out, and launchd still held it
  after 8 seconds or when your ctx ended. Nothing new was loaded. Make the call again once
  `launchctl print` exits 113 for the label.

## Know the limits

- On Windows, Task Scheduler expands `%name%` and gives no way to keep a `%`, so `Install` refuses
  a task whose command, arguments or working folder hold one. Write the command's full path.
- Task Scheduler has no per-user namespace. A caller running as an administrator can replace or
  delete another account's task of the same name. `Units` lists the user's tasks and the computer's
  together, whichever scope you ask for.
- A plan from `Stored` has no `Log` and no `Socket`, so an `Install` of it doesn't make the log
  owner-only or check what is at the socket's path. Install the `Description`'s plan for that.
- On macOS `Disable` removes the plist, as launchd starts each one it finds at login. Once the program
  stops, nothing is installed, and `Start` asks for an `Install`. For a unit that runs and doesn't
  start at login, call `Install` and then `Disable`.
- `State.Active` is known on Linux only. On macOS and Windows `ActiveKnown` is false.
- On macOS `Detail` reads `launchctl print`, which launchd writes for a person, and sets `Printed`.
  On Windows its `Phase` is `PhaseUnknown`. Decide on `Phase` and `PID`; only show `Reason`.
- `Move` ends the service's program, so it is refused to a caller that is that program, runs beneath it
  or is in its process group. Call it from outside the service.
- On macOS `Move` refuses a new program at the place macOS runs a translocated app from, which is gone
  once the app ends. The person moves the app to a folder of its own with Finder and opens it there.
- On Linux, systemd stops listening for a service that was started more than 5 times in 10 seconds, its
  default. A program on demand that exits right after each connection can reach that: have it stay a while.
  `Detail` then reads `PhaseFailed`. On macOS a start can wait up to 10 seconds after the last one.
- On Windows nothing listens for a service. Your caller runs `Start` when nothing answers, and connects
  again.
- On Windows `Move` matches `errors.ErrUnsupported`: Task Scheduler keeps the task, and no file of it is
  there to switch. `Install` the new plan.
- A `User` unit runs only once the person has logged in. To start theirs at boot on Linux, they run
  what `HostManager().BootCommand()` gives, with their account's name added. That is yours to tell
  them. The package never runs it, and doesn't say whether it was run already.

[docs/service.md](../docs/service.md) has the full list, with what each call runs and each refusal.

## Systems

- **Linux:** `systemctl --user` for `User`, and `systemctl` with systemd's system manager for
  `System`, its units in `/etc/systemd/system` or `/run/systemd/system`.
- **macOS:** `launchctl` in `gui/<uid>` with the plist in `~/Library/LaunchAgents` for `User`, and
  in the `system` domain with the plist in `/Library/LaunchDaemons` for `System`.
- **Windows:** `schtasks`, with the task's XML read once from a private temp folder. A `System`
  task is the computer's and is run elevated.
- **Anything else:** every call returns `ErrAbsent`.

## Reference

Every exported name is documented at
[pkg.go.dev/github.com/birdtable/go-proc/service](https://pkg.go.dev/github.com/birdtable/go-proc/service).
