# service/testdata

- `task.xml`, `task.xml.utf16`: a task's XML as `schtasks /query /xml` gives it, as plain text and
  as the 16-bit little-endian text Task Scheduler writes, with its byte order mark.
- `launchctl-print-<macOS version>-<case>.txt`: `launchctl print gui/<uid>/<label>` of a job, from a
  live run of `TestLaunchctlPrintsOfEachCaseAreReadAndRecordedOnMacOS` (`go test -tags live`) on
  that version of macOS, decoded from the test's line `record <case> <version> <base64>`. The cases:
  - `running`: `/bin/sleep 600` after `Start`.
  - `spawn-scheduled`: a KeepAlive job running `/usr/bin/false`, which launchd has scheduled to
    spawn again.
  - `codesigning`: a copy of `/bin/sleep` outside `/bin`, which code signing refused.

  27.2.1's were recorded on the Mac the fleet runs, and 26.7.2's on macos-latest, which ran the
  copy of `/bin/sleep`, so it has no `codesigning` file.

  The test empties each environment block and writes the home folder, the user name, the host name
  and the temp folder as `/Users/someone`, `someone`, `host` and `/tmp`, each as written and as its
  links resolve (macOS's `/var` is `/private/var`), so no file holds anything of the machine or
  person that recorded it. The 27.2.1 files were recorded with `user` for `someone`, and rewritten.
  `TestDetailReadsEachRecordedLaunchctlPrint` reads every one.
