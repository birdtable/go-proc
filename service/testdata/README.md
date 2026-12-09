# service/testdata

- `task.xml`, `task.xml.utf16`: a task's XML as `schtasks /query /xml` gives it, as plain text and
  as the 16-bit little-endian text Task Scheduler writes, with its byte order mark.
- `activated/`: the program of the live socket rows (`go test -tags live`), a module of its own so
  that go-socket stays out of go-proc's `go.mod`: it takes the socket its system passed it by
  go-socket's `listen.Activated(Name)`, as a caller's program does, and answers each connection with
  that name.
- `launchctl-print-<macOS version>-<case>.txt`: `launchctl print gui/<uid>/<label>` of a job, from a
  live run of `TestLaunchctlPrintsOfEachCaseAreReadAndRecordedOnMacOS` (`go test -tags live`) on
  that version of macOS, decoded from the test's line `record <case> <version> <base64>`. The cases:
  - `running`: `/bin/sleep 600` after `Start`.
  - `spawn-scheduled`: a KeepAlive job running `/usr/bin/false`, which launchd has scheduled to
    spawn again.
  - `codesigning`: a copy of `/bin/sleep` outside `/bin`, which code signing refused.

  There are two sets: macOS 27.2.1, with all three cases, and macOS 26.7.2, with `running` and
  `spawn-scheduled` only, as code signing there let the copy of `/bin/sleep` run.

  The test empties each environment block and writes the home folder, the user name, the host name
  and the temp folder as `/Users/someone`, `someone`, `host` and `/tmp`, each as written and as its
  links resolve (macOS's `/var` is `/private/var`), so no file holds anything of the machine or
  person that recorded it.
  `TestDetailReadsEachRecordedLaunchctlPrint` reads every one.
