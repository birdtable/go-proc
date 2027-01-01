# service: what each call runs, what it refuses, what it does not hold

The reference for [`service`](../service). The package doc on
[pkg.go.dev](https://pkg.go.dev/github.com/birdtable/go-proc/service) has the API.

## What each call runs

HostManager() names the manager every call below drives, from the same choice that picks the tool each call runs:
ManagerSystemd on Linux, ManagerLaunchd on macOS, ManagerTaskScheduler on Windows, and ManagerNone
on any other system, where every call is ErrAbsent. Its String is systemd, launchd, Task Scheduler
or none. A caller branches on it, not on the system's name.

A Manager answers four more things. Each starts nothing and reads nothing, so a test asks any
manager's answer on any system.

  - Tool() is the program every call drives it by, and the first word of each argv the Runner is
    given: systemctl, launchctl or schtasks, and "" for ManagerNone.
  - KeepsDisabled() says whether a unit that Disable turned off stays installed, so the system keeps
    the "off". It is true for systemd and Task Scheduler, and false for launchd, whose plist Disable
    removes, and for ManagerNone.
  - BootCommand() is the command a person runs so that their User units start at boot with nobody
    logged in: loginctl enable-linger for systemd, to which the caller adds the account's name, and
    nil for the others. No manager starts a unit that Description.Plan renders for User then by
    itself. The package never runs the command, and does not say whether lingering is on already.
  - DefaultPATH() is the PATH a unit gets when its description sets none, and whether the package knows
    it. For launchd it is /usr/bin:/bin:/usr/sbin:/sbin, the _PATH_STDPATH of Apple's paths.h. Apple
    does not document it as a job's PATH: a live test reads it from a user's agent on macOS in CI, and
    no daemon was looked at. launchctl config changes it on a Mac, and the package does not read that.
    For the others there is no answer, an empty path with ok false: systemd's differs by distribution
    and between the system manager and a user's, and Task Scheduler gives a task no environment of its
    own.

Install on Linux is systemctl --user daemon-reload, then enable --now of the
name; for a service on demand (OnDemand, below) it is disable of the service and enable --now of its
socket unit. On macOS it is launchctl bootstrap gui/<uid> of the plist when the label is not held, with a
bootout first when it is held and the plist changed, and before either launchctl print-disabled, as a
label disabled there is refused (ErrOnDisabledList, below). A changed plist is written after that
bootout and never before it (A changed plan on macOS, below). After every bootout, Install's, Remove's
and Stop's alike, launchctl print of the label is asked until it exits 113, and only then does the
next step run (ErrStillHeld, below). On Windows it is schtasks /create /tn <name>
/xml <file> /f. Remove undoes each, and each of Install and Remove ends by asking the tool again.
Query reads systemctl show -p LoadState,UnitFileState,ActiveState on Linux, launchctl print
gui/<uid>/<label> on macOS (exit 0 is held, 113 is not held) and schtasks /query /tn <name> /xml on
Windows (exit 1 is not installed); on macOS, when a plist is there, launchctl print-disabled
gui/<uid> too. Only machine answers decide: exit codes, systemctl show's properties and the task's
XML. No word a tool prints for a person is read, but on macOS that list and what Detail, Restart and
Move read (below), so a Windows in another display language and a reworded systemd answer the same. On any other system every call is ErrAbsent.

The task's XML is read to its end, and it is an error when it is not a single task in the form Task
Scheduler prints: when anything follows the task, when a part of it is there twice or in another
place than the task schema gives it, or when it holds a comment, a CDATA section, a directive or a
second declaration. schtasks prints in the console's code page, and Windows gives a character that
page does not have as a like one: a full-width ampersand (U+FF06) becomes &, which is read as text
unless letters and a semicolon follow it and make it a reference XML does not know, and a full-width
< (U+FF1C) becomes <. Each of the two can make Query an error, and so Detail, Disable, and
Install and Enable after they have registered the task. Remove goes by the exit code of schtasks
/query alone, so it still deletes such a task. In code page 65001 (UTF-8) every character is printed
as it is. A plan written by hand with free text inside one of its triggers is not covered by this:
that text stands beside the trigger's own Enabled.

## Is the manager running here (Check)

HostManager says which manager this system has. Check(ctx, scope, run) says whether it runs here and
answers for that scope, changes nothing, and needs neither root nor elevation. A yes is not leave to
install: a System plan is still root's, or an elevated caller's, alone. Its answers:

  - nil: the manager runs and answered.
  - ErrNotRunning: a plain no, whose text says what was seen.
  - ErrAbsent: a system with no manager this package drives.
  - ErrUsage: a scope that is neither User nor System, or a nil runner.
  - Any other error: the answer could not be read. It never matches ErrNotRunning, and its text is the
    system's or the tool's own. Do not read it as a no.

What it asks:

  - Linux, System: whether /run/systemd/system is a folder, which says that systemd is the init, as
    sd_booted(3) reads it. No program runs.
  - Linux, User: that first, then systemctl --user show -p Version. Exit 0 with a Version is a yes.
    systemctl exits 1 for every manager it did not reach, whatever the cause, so Check then looks for
    the manager's socket, systemd/private, in XDG_RUNTIME_DIR and in /run/user/<uid>. With no socket
    in either it is a no.
  - macOS, System: nothing. launchd is the first process of every macOS, so the answer is nil.
  - macOS, User: launchctl print-disabled gui/<uid>. Exit 0 is a yes, and exit 112 a no: launchd has
    no login session of that account. 112 is launchctl's own number, which no document of Apple's
    gives. It was seen on macOS 27.2.1, and a live test holds it on macOS in CI.
  - Windows, either scope: the state of the Task Scheduler service (Schedule), from the system's
    service manager with read access alone. No program runs, and no text in a display language is read.

Three cases where a caller may expect a yes or a no, and the answer could not be read:

  - XDG_RUNTIME_DIR is not set, as it may be under cron or sudo, or is another folder, while the user's
    manager runs. systemctl does not find it, but its socket is in /run/user/<uid>.
  - The user's systemd manager died and left its socket.
  - Root asks for User on macOS: launchd answers gui/0 with another error than the one for no session.

Where the cause is known, the error's text ends in what a person can do about it. The text is for that
person and may change, so don't parse it. What each error matches is as above.

| Seen | The remedy it names | It matches ErrNotRunning |
|---|---|---|
| Linux: the socket is in /run/user/<uid>, and XDG_RUNTIME_DIR is not set, or is another folder with no socket seen in it | set XDG_RUNTIME_DIR to /run/user/<uid> | no |
| Linux: no socket in either folder | log in as the account, or loginctl enable-linger with its name | yes |
| macOS: launchd has no session of the account | log in at the Mac's screen as the account | yes |
| macOS: root asks for User, and launchctl exits 125 | run it as the account that is logged in, not as root | no |

It names none for the rest, as the cause is not known there: a socket in the folder XDG_RUNTIME_DIR
names, as a manager that died leaves it, and any other exit. Nor does it where systemd is not the init,
or where Windows's Task Scheduler service is not running.

Check knows nothing of WSL's settings. kernel.WSL says whether this is WSL, where systemd may be off. To
turn it on, put `systemd=true` under `[boot]` in /etc/wsl.conf, then run `wsl --shutdown` in Windows and
start the distribution again.

## The computer's units (System)

A plan whose Scope is System is the computer's, not the user's. On Linux each call runs systemctl
with no --user, so systemd's system manager takes it, and its files are in /etc/systemd/system,
where enable makes its links, or /run/systemd/system, which is emptied at boot. On macOS each call
addresses launchd's system domain (launchctl bootstrap system, print system/<label>) and its plist
is in /Library/LaunchDaemons. On Windows the argv is a User plan's, run elevated, and the task is
the computer's as every task is. SystemFolders() gives the folders. The identity a unit runs as is
in its own body: User= in the unit, UserName in the plist, the Principal of the task's XML, and
root or SYSTEM where the body names none; the package reads none of them.

Install, Remove, Enable, Disable, Start, Stop and Restart of a System plan are refused, before anything is written or run,
with an error that matches ErrUsage, unless the caller runs as root on Linux and macOS or with an
elevated token on Windows. Query and Detail of one run for any caller on Linux and macOS, where
systemctl show and launchctl print answer any account; on Windows they are refused so too, since
Query reads a task as not held from schtasks' exit code alone and could not tell that from a refusal
to read the computer's task.

## One description, each system's plan (Description)

A Description says one program to keep as a service once for every system: its Name, Title (the text
the system shows for it), Scope, Argv (an absolute path and its arguments), Dir (the folder it runs
in), Log (the file its output and errors are appended to), Env (NAME=value pairs), Restart (RestartNever, RestartOnFailure or
RestartAlways), RestartDelay (how long the system holds back a run it starts again by itself), OneShot, Account, Sockets (the
one socket the system listens on for it) and OnDemand (a connection to that socket starts the program, and nothing else does). An empty Title, Dir or Log, a zero RestartDelay and no Sockets
write no key, so the system's own holds. Plan() renders it as this
system's plan,
which Install takes as any other:

| | Linux | macOS | Windows |
|---|---|---|---|
| file | Name.service in the scope's first folder | Name.plist in the scope's folder | the task's XML, no path |
| Title | [Unit]'s Description=, its % doubled; the socket unit has none | shown nowhere: launchd has no key for it, and the plist is the same with and without it | RegistrationInfo's Description |
| program | ExecStart=, each argument quoted | ProgramArguments | Command and Arguments |
| Env | one Environment= each | EnvironmentVariables | refused: a task has no environment of its own |
| started | WantedBy=default.target (User), multi-user.target (System) | RunAtLoad | LogonTrigger (User), BootTrigger (System) |
| OnFailure | Restart=on-failure | KeepAlive, SuccessfulExit false | RestartOnFailure: a program that could not be started is tried again, a minute apart; the task asks for 999 times. One that ran and ended is not run again, whatever its exit code, and not when it is killed (below) |
| Always | Restart=always | KeepAlive true | refused: Task Scheduler runs again only a task whose program could not be started |
| OneShot | Type=oneshot | nothing more: launchd runs it once at load | nothing more: a task runs once when triggered |
| Account | User= | UserName | the Principal: S-1-5-18, -19 and -20 as service accounts, any other with no password (S4U) |
| Dir | WorkingDirectory=, its % doubled | WorkingDirectory | the Exec's WorkingDirectory |
| Log | StandardOutput= and StandardError=, each append: to the one file, its % doubled | StandardOutPath and StandardErrorPath, the one file | refused: Task Scheduler keeps no output of a task |
| RestartDelay | RestartSec=, in seconds | ThrottleInterval, in seconds | refused: the task is tried again a minute apart |
| OnDemand | Name.service has no [Install] section, and only Name.socket is enabled | no RunAtLoad and no KeepAlive | refused, as Sockets is |
| Sockets | Name.socket beside Name.service: ListenStream=, FileDescriptorName=Name, SocketMode=0600 for a path, WantedBy=sockets.target; the service's Sockets=Name.socket | Sockets, keyed Name: SockType stream, SockPathName and SockPathMode 384 (0600), or SockNodeName and SockServiceName | refused: Task Scheduler holds no socket to hand a task |

The systemd unit is written by github.com/coreos/go-systemd/v22's unit serializer, each value
quoted first, so a newline or a carriage return in an argument or an environment value is an
escape inside its own line and never a setting of its own. User= takes no quoting, so the account
is written as it is, and one holding whitespace, a control character, a quote, a backslash or a %
is refused. The plist and the task are the package's own. An Account is taken for a System plan
alone, and with none the program runs as root or SYSTEM. A task has no time limit and runs on
battery. A System task carries a SecurityDescriptor, a protected DACL granting the Administrators
group and SYSTEM alone: without it the task inherits the Task Scheduler root folder's, which
grants the built-in Administrator account by its own SID. A System plan whose task XML is written
by hand, not rendered from a Description, carries what its XML says. Plan refuses, with ErrUsage and before anything is written: a
scope that is neither User nor System, an Account for a User plan, a name Install would refuse, no
program or one that is not an absolute path on the system (from / on Linux and macOS, from a drive's
root or a share on Windows), a Restart that is none of the three, OneShot with RestartAlways, and an
Env entry that is not NAME=value with NAME a letter or '_' and then letters, digits and '_'. On
Windows a % in the program or its arguments is ErrPercent, as at Install. So are, with ErrUsage, a
Dir or Log that is not an absolute path (or, on Linux and macOS, not in its clean form), a
RestartDelay below zero or not a whole number of seconds (launchd's ThrottleInterval is an integer),
and a RestartDelay with RestartNever, where nothing waits it out; on Linux a Dir or Log holding a
control character or a backslash, or ending in whitespace, since systemd takes those paths unquoted
and ends a line, joins the next or drops the whitespace there; and on Windows a Log or a
RestartDelay, which the task cannot carry, and a % in Dir is ErrPercent.

### The text a system shows (Title)

A Title is one line of text, and what is refused, with ErrUsage and before anything is written, is the
same on Linux, macOS and Windows, so a Description taken on one is not refused for its Title on
another:

  - a control character: a line end would begin a setting of its own in a unit, and a newer
    systemd ignores a description with any other;
  - text that is not UTF-8, or that holds a Unicode noncharacter, as U+FFFF: systemd ignores the
    description, and XML can't hold two of them;
  - whitespace at its start or end, which systemd drops;
  - a backslash at its end, which joins the unit's next line to it;
  - $(@ anywhere, which Task Scheduler reads as the start of a text to look up in a DLL;
  - more than 2035 bytes, each % counted twice: with Description= before it and the line's end after
    it, that is the longest line Program reads.

Every other character is shown as it is, a quote, a $, a % or a < too. Install of a service whose Title
alone changed stops and restarts nothing. On Linux the service's file is written and systemd reads it
again; the socket unit's file is as it was. On Windows the task is registered again, and its program
goes on. On macOS the plist is the one launchd holds, so nothing is done.

### A program that crashes on Windows (RestartOnFailure)

On Windows the task a Description renders does not bring back a program that crashed: Task Scheduler
tries again only one it could not start. A live test in CI's daily run watches each case for 150
seconds: a program that exits with 3, run by Start and by a trigger, one ended by taskkill /F and one
ended by Stop each ran once, and one that was not there at Start ran once it was put there, with no
second Start.

For a program that has to come back there, make the task's program one that keeps the worker running,
as [`keep`](../keep/README.md) does. It runs a child again however it ended, after exit 0 too, so it
is RestartAlways and not RestartOnFailure. A keeper that is itself ended stays down until the task is
started again: at the next login or boot, or by Start.

### The socket (Sockets)

A Description takes one stream socket: a Unix socket's absolute path in its clean form, or a TCP
address, an IP address and a port (127.0.0.1:8080, [::1]:8080). The system holds it while the
program is not running, starts the program on a connection, and hands it the socket at its start;
the program reads it as the socket named Name, as github.com/birdtable/go-socket/listen's
Activated(Name) does (LISTEN_FDNAMES on Linux, launch_activate_socket on macOS). A path's socket is
made 0600, so the manager's account's alone: the caller's for a User plan, root's for a System
plan. The program still starts at load or boot as without Sockets, and the socket starts it again on a
connection after it ends; with OnDemand only a connection starts it.

Plan refuses with ErrUsage, before anything is written: a second socket (more are a later change),
a host name, an address with no port, a port of 0 (the system would choose one the program is not
told), an address with a zone (systemd reads the % as a specifier), a relative path, a path not in
its clean form, and a path longer than the system's socket address holds, 107 bytes on Linux and
103 on macOS; on Linux a path holding a control character or a backslash, or ending in whitespace,
as for Dir and Log; and on Windows any socket, which is never dropped.

On Linux a plan's .socket file other than its unit is a socket unit, and its name is held to the
names Install takes for a unit. Install enables it with the service in one systemctl enable --now
and asks for each: a socket unit not installed and enabled fails the install, naming it. Remove
stops and disables the socket unit before the service, so no connection starts the program while
it is removed, removes the enable links of each whose disable failed, and fails if either is still
held. Query answers Installed and Enabled for both together, and Active for the service. Stop
stops the socket units with the service in one systemctl stop, so nothing listens for it and no
connection starts it again, and Start starts them with it in one systemctl start.

When the plan no longer names the socket unit Name.socket an earlier one left, Install stops and
disables it, then stops the service if it runs, and only then removes the socket unit's file. So when
Install is cut short there, or that stop fails, the same Install again finds the file, stops what still
runs, and has the service start without the old socket.

### A changed plan on macOS

When launchd holds the label and the plan's plist isn't the one on disk, Install boots the label out,
waits until launchd holds it no more, writes the new plist and bootstraps it, in that order. So the
plist on disk is never a newer one than launchd holds, which a later Install would leave alone as
already loaded.

  - **Cut short,** as by the end of its caller or of the computer, Install can leave the service down,
    with the old plist or the new one on disk, whole. launchd loads that one at the next login, or boot
    for a System plan. The same Install again finishes it at once.
  - **When the bootout or the wait after it fails,** as with ErrStillHeld (below), nothing was written.
  - **When the new plist can't be written or launchd refuses it,** the old one is put back and, when
    launchd held the label, bootstrapped again, so the old service runs. The error is the one of the new
    plist. When the old one isn't loaded either, the error says both, and the service is down.
  - **When ctx ends while launchd is given the new plist,** launchd may have taken it or not, so the new
    plist stays and nothing else is loaded. The error matches ctx's and says that the same call finishes
    it. An Install of the plan before goes back to that one. That is the way back, too, when launchd had
    refused the new plist just as ctx ended: the same call then fails each time.
  - **When the bootstrap fails and launchd may have the new plist all the same,** as with a Runner that
    has a time limit of its own, the new plist stays too. Install asks launchctl print before it puts
    the old one back: where the label is held, or the answer can't be read, nothing else is loaded, and
    the error says that the same call finishes it.
  - **Install a changed plan from outside the service.** Its own program is ended by the bootout, before
    the new plist is written, and the service is then down with the old plist on disk. Install doesn't
    refuse such a caller.

A label launchd holds whose plist is gone, as Disable leaves it, goes the same way, but for the old
plist, which isn't there to put back: when launchd refuses the new one, nothing is installed.

### A service that only its socket starts (OnDemand)

With OnDemand no login, no boot and no Install starts the program. Install has the system listen on the
socket. The first connection starts the program, and once it has ended the next one starts it again.

Plan refuses it with ErrUsage without exactly one entry in Sockets, and with a Restart other than
RestartNever: launchd starts a job it is to keep running when it takes the plist, before any connection.

What each call does:

| | |
|---|---|
| Install | the system listens and no program runs, after a Stop too. Over the same plan, a program a connection started goes on |
| Install over the same service as it starts at login | its program is stopped, nothing starts it at login any more, and it waits. On Linux systemctl disable takes away the service's enable link |
| Install at login over one on demand | it starts at login again, and now |
| Start | runs the program now, with no connection, after a Stop too, and the system listens again |
| Restart | ends the program if it runs, and runs it now as Start does, also where the service only waited |
| Stop | ends the program, and nothing listens, until the next login or boot, an Install or a Start |
| Enable, Disable | the system listens from the next login or boot, or doesn't; nothing is started or stopped. Enable in the place of the service as it starts at login, while that runs, is refused with ErrUsage, and the error names Install |
| Query | Installed and Enabled. On Linux that is a service systemd calls static with its socket unit enabled. A service that systemd calls enabled still has a link by which a login starts it, and reads not Enabled |
| Detail | PhaseWaiting when the system listens and no program runs, PhaseRunning, or PhaseStopped when nothing listens |
| Move | refused with ErrUsage, as every plan with a socket is. Install the new plan |

**To turn it off** so that nothing starts it, over a new login too, call Disable and then Stop. Nothing
listens then, and no login has it listen: on Linux neither unit has an enable link, and on macOS there is
no plist and no label. Install has it wait again. The other order ends the same. Cut between the two
calls, they differ:

  - After Disable alone the system still listens, and a connection starts the program, until Stop, a
    logout or a shutdown. No later login has it listen.
  - After Stop alone nothing listens now, and the next login or boot has it listen again.

In both cases make the two calls again. On macOS a Stop after both went through is an error, as nothing
is installed any more.

A Stop while connections come in ends the program, and one that waits unanswered does not start it again.
On Linux its socket unit is named first in the one systemctl stop.

**A program that ends often.** Each system holds back a program that is started again and again, and the
package leaves that as it is:

  - **Linux:** systemd starts a service at most 5 times in 10 seconds, unless the system sets another
    DefaultStartLimitBurst or DefaultStartLimitIntervalSec. Past that it fails the socket unit, and
    nothing listens any more. Detail then reads PhaseFailed with the Reason service-start-limit-hit. A
    program that exits at once without taking its connection gets there by that one connection, since
    systemd starts it again for the connection that still waits. So does one that answers a single
    connection and exits, when connections come quickly: have the program stay a while after its last one.
    Once the 10 seconds have passed, Install has it wait again.
  - **macOS:** launchd goes on listening, and starts a job at most once every 10 seconds
    (launchd.plist(5), ThrottleInterval). So the next connection can wait that long for its answer, and a
    program that exits without taking its connection is started again every 10 seconds. Detail reads
    PhaseWaiting between two runs, with how the last one ended as the Reason.

**On Windows** there is no such service, as Task Scheduler listens on no socket. Install it without
Sockets and OnDemand, with a program that listens by itself. When nothing answers, the caller runs
Start and connects again once the program listens.

The calls read the kind from the plan's files, so Stored's plan is treated as the Description's. A plan
written by hand is of the kind too when its files have that form: on Linux a Name.service with no
[Install] section that names a target or an alias beside a Name.socket that has one, and on macOS a plist
with Sockets and with no RunAtLoad, KeepAlive or other key launchd starts a job by. After Disable on macOS
there is no plist for Stored to read, so Detail of its plan, while the label is held, doesn't read
PhaseWaiting.

### The log (Plan.Log)

A Description's Log is its plan's Log too. Plan writes no file of it. Install makes it before the
unit is written, and refuses one it does not take before any tool is run: it opens the path read-only with O_CREAT, mode 0600, O_NOFOLLOW,
O_NONBLOCK and O_NOCTTY, then reads the opened file's own mode. So a log that was absent is made
owner-only and empty; a regular one already there with no group or other permission bit is kept
as it is; and a symbolic link (the open fails with ELOOP and follows nothing), a folder, a FIFO
(which the non-blocking open does not wait on), a device, or a file with any group or other
permission bit is refused with ErrUsage, with no unit written and no tool run. The file's owner is
not checked: a 0600 file of another account's that the caller may open is kept. Remove leaves the
log, so it can be read while the unit is gone. A Plan with Log is refused on Windows.

### Reading the program back (Program)

Program(Plan) reads the program and its arguments from the stored file at the plan's path, as the
system reads them. On Linux it is the one ExecStart= of [Service] in Name (a service), read by
go-systemd's unit reader and unquoted as systemd unquotes what Quote writes: words one space apart,
bare or in double quotes with \\, \", \n and \r as escapes, and % and $ doubled. On macOS it is the
plist's ProgramArguments, or its Program followed by ProgramArguments after the first, as launchd
runs them. A file a Description would not write is an error, never a guess: no ExecStart= or two, a
% or $ not doubled, a single quote, a semicolon, another escape, a prefix such as - on the program,
a relative program, or a line longer than go-systemd's reader takes (2048 bytes); in a plist,
neither key, two of one, or a value that is not a string or an array of strings. A plan the tool
would misread, or whose file is outside its scope's folders, is refused with ErrUsage, and an
absent file matches fs.ErrNotExist. On Windows Program matches errors.ErrUnsupported: Task
Scheduler keeps a task in its own store, and the package keeps no file of one.

### A unit by its name alone (Stored, Units)

Stored(name, scope) is the plan of a unit as this system has it stored, for a caller that holds no
Description of it. The name is in the form Description.Name takes, and Plan.Name is what the system
calls the unit. It runs no program.

| System | Plan.Name | Plan.Files |
|---|---|---|
| Linux | `name.service` | `name.service` in the folder a Description's plan is written to, then `name.socket` of that folder when it is there |
| macOS | `name` | `name.plist` in that folder |
| Windows | `name` | one file with no path and no body, as the package keeps no file of a task |

- **With the file there** its bytes are the Body, so every call takes the unit as it is. A plist whose
  Label is another name is an error that says which. So is a unit file on Linux, the service's or the
  socket's, that holds a NUL, or a carriage return with no newline after it: systemd ends the line
  there, and no call takes a plan with such a file. The error says which byte it is, and does not match
  ErrUsage. Units lists the unit all the same. Mend the file, or remove it.
- **With no file there** the Body is empty. Query, Detail, Start, Stop, Restart and Remove take the plan,
  as launchd can hold a label whose plist Disable removed, and so does Disable on Linux and macOS.
  Install and Enable refuse it with ErrUsage before anything is written or run, and so does Disable on
  Windows, which makes the task again from its XML. So on Windows these three need a Description's plan.
- **Before a call that changes the unit**, a caller that means its own alone looks at Files[0].Body. With
  no file there the plan names whatever unit the system holds by that name, a distribution's too: Start,
  Stop, Restart and Remove act on that one, and so does Disable on Linux. On Windows the Body is always
  empty.
- **A link in the folder on Linux** is listed by Units and read through by Stored, but for a masked socket
  unit with no service file, which Units leaves out. A masked unit, a link to /dev/null, gives an empty
  Body, and Remove deletes the link, which unmasks the unit. An alias or a linked unit gives the text of
  the file it points at, and Stop and Remove act by the link's name.
- **A timer on Linux** has a unit of its own, name.timer, which is not in the plan. Stop leaves it to
  start the service again and Remove leaves it enabled, so take the timer's unit away first.
- **A file that can't be read** is an error, never no file.
- **Log and Socket are empty**, as a stored file doesn't say which of its paths they were. An Install or
  Enable of a stored plan so makes no log owner-only and doesn't check what is at a socket's path.
  Install a Description's plan where they matter.
- On Linux, with the service's file gone, Remove doesn't know the enable links its [Install] section
  named, and leaves any that are there.

Units(ctx, prefix, scope, run) is the names of the units that start with prefix, sorted, in the form
Stored takes. An empty prefix is refused with ErrUsage: the folder holds other programs' units, and a
name may go straight into Remove. A name Stored refuses, as one with a capital or an @, or too long, is
left out.

- **Linux and macOS:** the .service and .socket files, or the .plist files, of the folder a
  Description's plan is written to. No program runs. A folder that is not there gives none, and one that
  can't be read is an error. A plist is listed by its file's name, and Stored refuses one whose Label is
  another.
- **A socket unit with no service file on Linux** is listed too, and a service with its socket once. Of
  such a name Stored gives an empty Files[0].Body and the socket unit second. Query reads not installed,
  Install and Enable refuse the plan, Program matches fs.ErrNotExist, and Stop and Remove end the socket
  and remove it. **The socket may be in use:** with Accept=yes it starts name@.service, and with Service=
  the service it names. Stop and Remove leave those services as they are, and nothing starts them on a
  connection then. So remove only the names you know as your own. To see whose a socket is, look at
  Files[1].Body, as Files[0].Body is empty for each of them. Files[1] is missing where the file went after
  Units listed it. **A masked one is not listed:** a person made that link to /dev/null to keep the socket
  shut, and Remove would delete it. The plan names name.service all the same, wherever systemd finds it:
  `systemctl --user edit --full foo.socket` copies a distribution's socket unit into the folder with no
  foo.service beside it, and Remove of foo then stops and disables the distribution's foo.service.
- **Windows:** the tasks of the root folder in what `schtasks /query /fo csv /nh` prints, read by their
  place in the row and by no word, as the words are in the display language. A listing with no row, or
  with a row that doesn't start with a task's path, is an error. Task Scheduler has no folder of a
  user's own, so either scope lists the user's tasks and the computer's, as far as the caller may
  read them. A line that starts with no quote is passed over, as text for a person. Not seen: whether
  schtasks can print an error about one task as such a line, among the rows and with exit code 0. That
  task would be missing from the names, with no error.

## Start, Stop, Restart and Detail

Start runs the unit now: systemctl --user start on Linux, launchctl kickstart gui/<uid>/<label> on
macOS, which runs the job when nothing runs and ends nothing, and schtasks /run /tn <name> on
Windows. Stop ends the program and keeps the unit installed, so Start runs it again with no
Install: systemctl --user stop on Linux, launchctl bootout gui/<uid>/<label> on macOS, and
schtasks /end /tn <name> on Windows. On Linux a timer plan's service, <stem>.service among its
files, is stopped with the timer, since stopping a timer alone leaves a run of its service in
flight to its end. On Windows a task rendered with RestartOnFailure is not run again after Stop.
On macOS ending the program alone is no stop, since launchd
runs a KeepAlive job again, so Stop boots the label out and leaves its plist on disk; launchd
takes that plist again at the next login, or at boot for a System plan. A label launchd does not
hold whose plist is on disk with the very bytes the plan writes is such a stopped unit: Query reads
it Installed and Enabled, Detail adds PhaseStopped, a Stop again runs nothing, and Start and
Restart, whose kickstart exits 113 for it, bootstrap the plist and kickstart once more. Any other
plist at the path is not the plan's unit, and is neither read as installed nor bootstrapped. So
Stop of a label launchd holds whose plist on disk is not the plan's is an error that names
Install, which boots out a changed plist and bootstraps the plan's, and nothing is booted out:
booted out, the label could not be started again. A label it holds with no plist on disk, as Disable
leaves it, is booted out by its name, and nothing of it is installed then. A
unit whose program does not run is no error to Stop; one the system does not hold is the error
Start gives for it, the tool's own exit (5 from systemctl, 1 from schtasks, and on macOS launchctl
print's 113 with no plist of the plan's on disk), never bootout's 3. Of Stored's plan of a socket unit
with no service, which systemctl would exit 5 for though it stopped the socket, Stop names the socket
unit alone and is nil. Restart ends the program and runs it again: systemctl --user restart on Linux, and
schtasks /end then /run on Windows, where /end exits 0 whether or not the task runs, so a task that
was not running is run. On macOS it is launchctl kickstart -k, then launchctl print; when the print shows no pid, or
a state other than running, one plain kickstart follows, since code signing can refuse the first
spawn after -k and a plain kickstart does nothing to a job that runs. Each refuses a plan as
Install does, is an error for a unit the system does not hold, and is ErrAbsent where there is no
tool.

Start after a Stop does not wait for the RestartDelay, and on macOS Restart does:

- **macOS**, measured on 26.7.3 with a user's agent, RestartOnFailure and a RestartDelay of 20 seconds,
  whose program exits 0 when stopped. It ran again within 0.1 seconds of Stop's return, whether it had
  run for 3 seconds or for 25. Stop boots the label out and Start bootstraps it anew. A live test in CI
  holds it to less than 10 seconds. **Restart** there waits until the delay has passed since the
  program's last start: the agent that had run for 3 seconds was down for 17 more, and Restart returned
  only then, while the one that had run for 25 ran again within 0.2 seconds. So give Restart a ctx that
  lasts as long as the delay, or call Stop and then Start. A daemon was not looked at.
- **Linux**, from the documentation and not measured: systemd.service(5) calls RestartSec= "the time to
  sleep before restarting a service (as configured with Restart=)", so it is of the restarts systemd
  makes by itself.
- **Windows** refuses a RestartDelay, so there is none to wait for.

Detail reads, on Linux, systemctl show -p
LoadState,UnitFileState,ActiveState,SubState,Result,MainPID,FragmentPath: ActiveState active or
reloading is PhaseRunning, inactive PhaseStopped, failed PhaseFailed and any other PhaseUnknown,
with MainPID as the PID, FragmentPath as the Path, and Result as the Reason when it is not
success. For a service on demand whose program does not run it reads the socket unit's
LoadState,UnitFileState,ActiveState,Result too: active is PhaseWaiting, inactive PhaseStopped, and failed
PhaseFailed with that Result as the Reason. On macOS launchd gives no machine answer for a pid, so Detail reads the keys launchctl
print prints for the job itself, one tab in (path, pid, state, last exit code, last terminating
signal, last exit reason), and sets Printed: a pid or a state of running is PhaseRunning, a last
exit by a signal, an exit code other than 0 or a last exit reason is PhaseFailed, any other state
PhaseStopped, and a print with no state PhaseUnknown; the Reason is the last exit reason as
printed. For a service on demand PhaseFailed and PhaseStopped of a held label are PhaseWaiting, and the
Reason of a run that failed is its last terminating signal or last exit code where no last exit reason is
printed. On Windows Detail is Query's State and PhaseUnknown. A unit the system does not hold is
its State, PhaseUnknown and no error. Restart on macOS reads the same keys, and Move those and the
key program. The one other text for a
person that any call reads is launchd's list of disabled labels (below).

The caller decides on Phase and PID alone, and so does Move, and only shows Reason to a person: it is the tool's own
text, which another release or display language may word otherwise. Where Printed is set, Phase
and PID come from that text too; a launchd that renames a key reads PhaseUnknown or PID 0, never
another job's pid, since a nested block's keys are left out.

## A program in a new place (Move)

Move(ctx, from, to, run) has an installed service start its program from another place: from a plain
file, or a link to it, to the file inside an app bundle (App.app/Contents/MacOS/App), or back. from is
Stored's plan, which the caller has looked at with Program; to is the same Name, Scope and one file at
the same path. The text of the file may differ in more than the program.

What it runs, after the questions Query asks:

  - On macOS, for a label launchd holds: launchctl bootout of the label and the wait of ErrStillHeld,
    then the rename of the plist, then launchctl bootstrap when the service ran. For a label that is
    not held, the rename alone.
  - On Linux: the rename of the unit, systemctl daemon-reload, and systemctl restart when the service
    ran.

The file is written beside the old one and renamed over it, so one whole file is there at every
moment and nothing is removed first. Then the system is asked again, and one that does not answer
installed and enabled counts as one that did not take the file. On macOS launchd must hold the label of a
service that ran, as after Install: a bootstrap that exits 0 and loads nothing did not take the file.

Which service is moved:

  - One not installed, not enabled, masked, or on launchd's list of disabled labels is left alone:
    false and no error.
  - One the system holds by to's file already is left alone too. The file on disk does not settle that.
    On Linux a NeedDaemonReload of yes with an ExecStart that is not to's program, and on macOS a program
    key of launchctl print that is not, say that the system still holds another file, and the move is
    made. A change of another key with the program the same is not seen so. On macOS nothing is run for
    it. On Linux systemctl daemon-reload is, with no restart, and Move is false: from systemd 255 a
    NeedDaemonReload is yes too while the enable of any other unit waits for a reload. Then the unit is
    asked again, and a file of to's that systemd refuses is an error, at each call; nothing is put back.
  - One that is stopped stays stopped. On macOS a label that is held with no program running is
    started when the KeepAlive of its plist has launchd start it again, and else booted out. A
    KeepAlive that is a dict is read as this package writes it, SuccessfulExit false, by which launchd
    starts the program again after a failure alone. A plist written by hand with another dict, as
    SuccessfulExit true or PathState, is read so too: between two runs, after an exit of 0, its service
    counts as stopped and is left down. Start it after the move.

A Move cut short, by the end of its caller, by its ctx or by ErrStillHeld, is finished by the same call.
What each cut leaves of a service that ran:

  - Before the bootout or the rename: the service as it was, and the mark.
  - On macOS after the bootout: a service that is down, with the old plist or the new one on disk,
    whole. launchd loads it at the next login, or boot for a System plan.
  - On Linux after the rename: a program that runs on from the old place, and the new unit on disk.
  - After the start: the service in its new place, and the mark, which the same call removes. On macOS
    that call restarts nothing.

The mark is the file .<Name>.moving beside the service's file, which neither systemd nor launchd reads.
Move writes it first when the service runs, and removes it last. It is how the same call knows a
service that is down by the cut from one that was stopped. Stop, Disable and Remove remove it, so a
service stopped by them after the cut is not started. One stopped by the system's own tool is.

On Linux a cut between the rename and the daemon-reload leaves systemd with the old unit, by which a
restart or a start runs the program of the old place. So when the mark is there, and only then, Restart
and Stop run systemctl daemon-reload too, and the mark goes last:

  - Restart reloads and then restarts. When the reload fails nothing is restarted.
  - Stop stops the service and then reloads, so the service is stopped whatever the reload gives, and a
    Start after it runs the program of the file on disk.

When one of the two calls fails, it is an error and the mark stays: make the same call again.

A call that brings the service up again after the cut removes the mark too, once it went through:
Restart, and on macOS Install and Start. So a service that ends by itself later is not started by the
next Move. Two leave the mark:

  - Install and Start on Linux. systemctl leaves a program that runs as it is, and after a cut between
    the daemon-reload and the restart that is the program of the old place, with nothing but the mark to
    say so. Make the same Move again, or Restart.
  - Enable, on both, as it starts nothing: the service is down still.

On Linux Disable and then Enable after such a cut leaves the program of the old place running with no
mark, until its next start: Disable removes the mark and ends no program. The same Move is then false.
Restart has the service run from the new place.

When the system does not take the new file, the old one is put back and the service, when it ran, is
started again from it, and the system is asked about that one in the same way. The error is the
system's. When that fails too, the error says both, and the mark stays. Move does not watch the program: one that starts and then fails is no error. Ask Detail.

Move refuses, with every file as it was and nothing run but questions:

  - With ErrUsage, plans of two names, scopes or paths, a plan of more than one file or with a socket
    (Install the new plan, which has the system listen for it too),
    a unit that is no .service, a file whose program Program could not read, and a plist that does not
    set RunAtLoad or that has a key launchd starts it by (StartInterval, StartCalendarInterval,
    StartOnMount, WatchPaths, QueueDirectories, Sockets, MachServices or LaunchEvents).
  - A file on disk that is neither from's nor to's, as someone changed it since it was read.
  - A program that is not there or cannot be run, when the service would be started: launchd takes such
    a job all the same. For a stopped service it is no error, so a service can be stopped, its app put
    in place and the service moved in any order.
  - A caller that is the service's program, runs beneath it or is in its process group, as the move
    ends that program and would end the caller with it. On Linux a program the service started that has
    left both is not seen, though systemd ends it with the unit.
  - With ErrUsage on macOS, a new program that is translocated. macOS runs an app that was downloaded
    and not yet moved by Finder from a read-only mount with a made-up path, which is gone once the app
    ends. The test is the kind of the mount, nullfs, and not the path. The error tells the person to
    move the app to a folder of its own with Finder, open it from there and try again. The app's first
    place is not looked for. The old program is not tested, so a service can be moved off such a mount.

On Windows Move is an error that matches errors.ErrUnsupported and runs nothing: Task Scheduler keeps
a task in its own store, so there is no file to switch. Install the new plan there.

## Start at login or not (Enable and Disable)

Enable sets a unit to start when the user logs in, or for a System plan when the computer boots, and
Disable sets it not to. Neither starts or stops anything: what runs goes on with the same pid, and
what does not run stays so. Query's Enabled says which is set, also for a unit that does not run.

| | Linux | macOS | Windows |
|---|---|---|---|
| Enable | the files written, then daemon-reload and enable of the service and its socket units, with no --now | the plist written, and no launchctl command that changes anything; a label disabled on launchd's own list is refused (below) | schtasks /create /f of the plan's XML with each trigger's Enabled true |
| Disable | disable of the service and its socket units, with no --now; the files stay | the plist removed | schtasks /create /f of the plan's XML with each trigger's Enabled false |
| Enabled is read from | UnitFileState | a plist at the plan's path, and launchd's own list, which must not have the label as disabled (below) | the Settings' Enabled and the triggers': one that is on, or a task with none |

Enable of a plan that was never installed installs it, and Start then runs it. Disable of one that is
not installed is no error and writes nothing. Each ends by asking the tool, and an answer other than
the one asked for is an error. On Linux Disable also disables a socket unit Name.socket an earlier
plan left, in the same command, as it would start the service at the next login.

What the other calls do after either:

| | after Enable, when it does not run | after Disable, while it runs |
|---|---|---|
| Install | Linux and macOS: it is run. Windows: Install starts nothing | enabled again. Linux and Windows: the program goes on. macOS: it is restarted |
| Start | runs it | nothing to do |
| Stop | no error | the program ends. Linux and Windows: the unit stays, and Start runs it. macOS: nothing of it is installed |
| Remove | removed | removed |

launchd takes at login each plist it finds in the folder, so on macOS not to start at login is to have
no plist there. What follows from that, on macOS alone:

  - After Disable, a label that runs is Installed and not Enabled until it is stopped or the user logs
    out. Then nothing of it is installed, and Start is an error that names Install. Disable of a unit
    that is already stopped ends there at once.
  - Install of a label launchd holds whose plist is gone restarts its program, as the package cannot
    tell which plist launchd has read. Enable puts the plist back and restarts nothing.
  - For a unit that runs and does not start at login, call Install and then Disable.
  - Disable, then a changed plan, then Enable, while the old program runs, leaves the old program
    running, and a later Install finds the plist unchanged and leaves it too. Stop and then Start takes
    the new one.

A plan that names nothing to start it is refused with an error that matches ErrNoLogin, and ErrUsage
too, before anything is written or run: by Enable on Linux when the [Install] section of the unit or of
a socket unit of the plan names no target and no alias, other than a service on demand beside its socket
unit, and by both calls on Windows when the task has
no trigger, or has one that is not a LogonTrigger or a BootTrigger. A Linux unit with an alias alone is
taken, and Query then reads it Enabled, but it starts at login only if another unit that does names
that alias. Enable of a changed plan is refused with ErrUsage, before anything is written, when
something that runs has to stop for it, and the error names Install, which stops it: on Linux a socket
unit that is new, changed or no longer in the plan while it or the service runs, and on macOS a label
launchd holds whose plist on disk is not the plan's.

The tests ask each system's own tool what is set, and that a program that runs keeps its pid. None
logs out and in or restarts a computer: that systemd starts an enabled unit, launchd a plist in its
folder and Task Scheduler a task whose trigger is on is those systems' own documentation.

### A label disabled on launchd's own list (ErrOnDisabledList)

launchd keeps a list of disabled labels for each domain, which outlives a login and a boot: launchctl
disable gui/<uid>/<label> puts a label on it (system/<label> for a System plan). By launchd's manual
such a label cannot be loaded until it is enabled there again, and on macOS 26.7.3 launchctl bootstrap
of one in the login session exits 5. On macOS Install, Enable, Query, Move and Detail read that list, as
launchctl print-disabled prints it:

  - Enable and Install of a label disabled there return an error that matches ErrOnDisabledList, and
    not ErrUsage, before anything is written or booted out. So a label that runs goes on running, and
    an Install at each start of a program returns the error for an unchanged plist too. The error
    holds the command that enables the label, launchctl enable gui/<uid>/<label> or system/<label>.
    The package never runs it: someone chose to disable that label, and the caller asks them.
  - Query and Detail read a label disabled there Installed as before and not Enabled, so Move leaves it
    alone.
  - Remove, Disable, Stop, Start and Restart do not read it.

The list is text for a person, one line a label: "<label>" => disabled, or => enabled for one that
was enabled again. That form was seen on macOS 26.7.3 and 27.2.1; by others' reports macOS 13 and later print
those words and macOS 12, which this package's Go does not run on, printed true and false. A label
with no line is not disabled. Any other word for the plan's label, output with no whole list, or an
exit other than 0 is an error of the call, never a guess.

### A label launchd still holds (ErrStillHeld)

launchctl bootout can answer before the job's program has ended, and until it has, launchd holds the
label and takes no plist of it. So after a bootout Install, Remove, Stop and Move ask launchctl print
gui/<uid>/<label> (system/<label> for a System plan) every 100 ms, until it exits 113:

  - The wait ends with the caller's ctx, or after 8 seconds. A label launchd still holds then is an
    error that matches ErrStillHeld, and ctx's error too where ctx ended the wait. It names the label.
    Nothing new was loaded: Install has written nothing, and Remove and Move keep the plist on disk.
  - launchd goes on ending the program, and does not start it again by itself before the next login or
    boot. Make the same call again once launchctl print exits 113 for the label.
  - launchd ends a program by SIGTERM, and by SIGKILL once the job's ExitTimeOut is over. With none in
    the plist that is 5 seconds, as launchctl print showed it on macOS 27.2.1. A plist that sets a
    longer one, or 0, which is no end, can outlast the 8 seconds: a program that uses that time
    makes the call ErrStillHeld.
  - A launchctl print that could not be read, any exit but 0 and 113, is an error of its own and does
    not match ErrStillHeld. The exception is one that fails as the wait ends, after an earlier one said
    that the label was held: that is ErrStillHeld.
  - A bootstrap launchctl refuses once the label is gone returns its exit and text, and says that
    launchd held no such label just before. launchctl exits 5 for several causes, so the package reads
    no cause from it and does not try again.

A Runner that stands in for launchctl in a test sees that launchctl print after each bootout, and
answers 113 once the label is gone.

## What a plan is refused for

A plan is refused before anything is written or run, with an error that matches ErrUsage, when its
runner is nil; its name is empty, longer than 230 bytes, holds a capital or a character outside
lower-case ASCII letters, digits, '.', '-' and '_', starts with '-' or '.', ends in '.', or begins
(before its first '.') with a Windows device name; a file is not an absolute path in its clean
form or not in one of its scope's folders (Folders() for User, SystemFolders() for System); its
Scope is neither User nor System; it is System and the caller is not root or elevated (above); on
Windows its file has a Path; on macOS or Windows it has other
than one file; on macOS the plist's top Label is not the plan's name, or its file is marked UTF16;
on Linux a file holds a NUL, or a carriage return with no newline after it; or on macOS or Windows
the body declares a DOCTYPE with an internal subset. On Windows Install of either scope is refused
to a caller whose token is elevated without the Administrators group (below), and it refuses a task's XML
that does not parse, whose root element is not a Task, that declares an encoding other than UTF-8
or UTF-16, or whose Command, Arguments or WorkingDirectory hold a % (ErrPercent). The name rules
exist because the three tools read *, ? and [ as a pattern of many units (schtasks /delete /tn *
is every task on the computer), '-' as an option, '/' as a step of launchd's domain and '\' as a
folder of Task Scheduler, and because Task Scheduler and macOS's default file system read App as
app. On Linux and macOS each file is written only when its bytes differ, through a file beside it
renamed over it, with mode 0600, in a folder made 0700 if it is missing.

## What it does not hold


  - Another account's task on Windows. Task Scheduler has no per-user namespace: a name is the
    computer's, and /f overwrites and deletes without asking. The name rules keep a plan in the
    root folder, but a caller that runs as an administrator can still replace or delete another
    account's task of the same name there.
  - The folders above the task's folder on Windows, for a caller that is not elevated. Its task's
    folder is the user's alone and held (its owner and its only DACL entry are the user, its
    descriptor is read back, and the handle shares no delete), but schtasks reads task.xml by a
    path below the temp folder os.TempDir gives. An account that may rename or replace one of the
    folders above it can put another folder there before schtasks reads it. Keep the temp folder
    and the folders above it the user's. An elevated caller's task folder, of either scope, is in
    the system's own temp folder (SystemTemp, or the Windows folder's Temp), not the TMP or TEMP
    the same user's token that is not elevated may set, and is owned by Administrators and grants
    it and SYSTEM alone, so that token cannot write task.xml before the elevated schtasks reads it.
    A caller whose token Windows reads as elevated without the Administrators group is refused
    every install, of either scope, with an error that matches ErrUsage, before anything is written
    or run: its task folder could be neither the user's own nor the Administrators'. Windows reads a
    token as elevated by its privileges and groups, whatever UAC did, so this is a member of Backup
    Operators or another privileged group, and a service account's own token too (LOCAL SERVICE,
    NETWORK SERVICE, a virtual or managed account). Such a caller is refused every call of a System
    plan as well, as any caller without Administrators is. Install from a token that holds
    Administrators, the one way for a service account; a user whose token UAC split may install a
    User task from the token it did not elevate.
    A temp folder on a remote volume is refused, and on a file system that keeps no ACLs (FAT,
    exFAT) the install is refused.
  - The program of a systemd command line. Quote("linux", s) is for an argument: the program comes
    first and is an absolute path, so it starts with '/' and never with one of systemd's prefix
    characters ('-', '@', '+', '!', ':').
  - Active on macOS and Windows. Neither tool gives a machine answer for whether the program runs
    now, so State.ActiveKnown is false there.

What a person does that the install cannot do for them is the caller's to list beside its Plan and
show. For User units that start at boot with nobody logged in, that is the command
HostManager().BootCommand() gives.
