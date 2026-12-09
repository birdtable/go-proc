# kernel

`kernel` reads the running kernel's release and version, and says whether the program runs under
the Windows Subsystem for Linux (WSL). It reads no file and starts no program. The package's
README has the quick start; this page says what each system gives and what `WSL` decides on.

## What each system gives

| System | Call | `Release` | `Version` |
|---|---|---|---|
| Linux, macOS, other Unix | `uname(2)` (golang.org/x/sys/unix) | `uname -r`'s: `6.8.0-49-generic`, `24.1.0` | `uname -v`'s |
| Windows | ntdll's `RtlGetVersion` (golang.org/x/sys/windows) | `<major>.<minor>.<build>`: `10.0.26100` | the service-pack string, empty from Windows 10 on |
| anything else | none | | `Read`'s error matches `errors.ErrUnsupported` |

Each Unix field is cut at its first NUL. On Windows `RtlGetVersion` gives the version the system
runs. `GetVersionEx` would give 6.2 to a program whose manifest names no later Windows.

## WSL

`WSL` is true only on Linux, when "microsoft" appears, in any case, in the running kernel's
release or version. Microsoft builds every WSL kernel:

- WSL1 runs no Linux kernel, and reports a release like `4.4.0-19041-Microsoft`.
- WSL2 runs Microsoft's own kernel, with a release like `5.15.167.4-microsoft-standard-WSL2`.

A distribution's own kernel does not count. It reads `uname(2)`, not `/proc/version`, so a container whose `/proc` is
not mounted still gets an answer. On macOS, Windows and anything else `WSL` is false with no
error: a Windows process is not under WSL. On Linux its error is `Read`'s.

A custom WSL2 kernel whose builder dropped "microsoft" from its name reads as plain Linux.
