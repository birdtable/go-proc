# load

Read the system's load average, and refuse where there is none.

[![Go Reference](https://pkg.go.dev/badge/github.com/birdtable/go-proc/load.svg)](https://pkg.go.dev/github.com/birdtable/go-proc/load)

`load` gives you the one, five and fifteen minute load averages and the number of CPUs. On Windows,
which keeps no load average, it gives you how many CPUs were busy over a window you choose. It sets
no threshold. You decide what a figure is too high for. It starts no program.

```
go get github.com/birdtable/go-proc/load
```

```go
r, err := load.Read()
if errors.Is(err, load.ErrNoAverage) {
	return // this system keeps none: wait as usual
}
if err != nil {
	return err
}
if r.One > float64(r.CPUs) {
	time.Sleep(time.Second) // busy: give it a moment
}
```

## What's inside

- `Read()`: a `Reading` with `One`, `Five`, `Fifteen` and `CPUs`.
- `ErrNoAverage`: every refusal of `Read` matches it, and it matches `errors.ErrUnsupported`.
- `Online()`: the CPUs the machine has online, whatever your process may use.
- `Busy(ctx, window)`: a `BusyReading` with `Busy` and `CPUs`, on Windows alone.

None of them returns a zero figure in place of an error.

## How busy Windows is

```go
r, err := load.Busy(ctx, time.Second)
if err != nil {
	return err
}
if r.Busy > 0.9*float64(r.CPUs) {
	time.Sleep(time.Second) // nine tenths of the machine is busy
}
```

`Busy` takes as long as the window, which is 100 milliseconds or more. `r.Busy` is the CPUs' worth
of time spent busy in it: 2.5 is two and a half CPUs busy for the whole window.

It is not a load average, so don't compare it with a limit you set for one. A load goes on rising
with what waits for a CPU. `Busy` stops at `CPUs`, so it is never above the CPU count. Compare it
with a share of `CPUs` that you choose. It counts your own program's work too.

## Systems

- **macOS:** `Read` reads the `vm.loadavg` sysctl.
- **Linux:** `Read` reads `/proc/loadavg` (and `sysinfo(2)` if it cannot) through gopsutil.
- **Windows:** `Read` returns `ErrNoAverage`, as Windows keeps no load average. `Online` counts
  the processors active in every processor group, by `GetActiveProcessorCount`. `Busy` reads
  `GetSystemTimes`, which covers one processor group, so it refuses a machine that has more, as one
  with over 64 processors does.
- **Everything else:** `Read` returns `ErrNoAverage`, and `Online` an error that matches
  `errors.ErrUnsupported`.

Everywhere but Windows, `Busy` returns an error that matches `errors.ErrUnsupported`, and so does
its refusal of a second processor group.

The load averages are not the same everywhere: macOS counts threads waiting for a CPU, and Linux
counts those in uninterruptible sleep too, as on a disk.

## Reference

Every exported name is documented at
[pkg.go.dev/github.com/birdtable/go-proc/load](https://pkg.go.dev/github.com/birdtable/go-proc/load).
