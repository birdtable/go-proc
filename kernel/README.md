# kernel

Read the running kernel's release and version, and whether the program runs under WSL, with no
file read and no program started.

[![Go Reference](https://pkg.go.dev/badge/github.com/birdtable/go-proc/kernel.svg)](https://pkg.go.dev/github.com/birdtable/go-proc/kernel)

`kernel` gives you the kernel's release and version as the system names them, and `WSL`, which
owns the check that tells WSL from plain Linux. You read no `/proc` path for either.

```
go get github.com/birdtable/go-proc/kernel
```

```go
in, err := kernel.WSL()
if err != nil {
	return err
}
if in {
	// under WSL: the Windows drives are under /mnt
}
```

## What's inside

- `Read()`: a `Kernel` with `Release` and `Version`.
- `WSL()`: true only on Linux, when "microsoft", in any case, is in the running kernel's release
  or version. Microsoft builds every WSL kernel, so WSL1's `4.4.0-19041-Microsoft` and WSL2's
  `-microsoft-standard-WSL2` release both count. It is false with no error on macOS and Windows:
  a Windows process is not under WSL. Its error is `Read`'s.

## Systems

- **Linux, macOS and the other Unix systems:** `uname(2)` through golang.org/x/sys/unix.
  `Release` is what `uname -r` prints and `Version` what `uname -v` prints.
- **Windows:** ntdll's `RtlGetVersion` through golang.org/x/sys/windows, which gives the running
  version whatever the program's manifest says. `Release` is `<major>.<minor>.<build>`
  (`10.0.26100`), and `Version` is the service-pack string, empty from Windows 10 on.
- **Anything else:** `Read` returns an error that matches `errors.ErrUnsupported`, and `WSL` is
  false with no error.
