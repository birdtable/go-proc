# keep

Keep one child process running for each item of a list, and read the list again and again.

[![Go Reference](https://pkg.go.dev/badge/github.com/birdtable/go-proc/keep.svg)](https://pkg.go.dev/github.com/birdtable/go-proc/keep)

`keep` reads your list every `Every`. It starts a child for each item, ends the child when its
item leaves the list or its value changes, and runs it again `Again` after it ended while its
item is still listed. Each child is one `proc.Run` under a context of its own, so the stop signal,
the `Grace` and the kill of its whole tree are `proc`'s. It uses the standard library and `proc`.

```
go get github.com/birdtable/go-proc/keep
```

```go
ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
defer cancel()
worker := "/usr/local/bin/worker" // your program, by its full path

err := keep.Keep(ctx, keep.Set[string]{
	Items: func() ([]keep.Item[string], error) { // read again every Every
		return []keep.Item[string]{{Key: "web", Value: "8080"}, {Key: "jobs", Value: "4"}}, nil
	},
	Every: 5 * time.Second,
	Again: time.Second, // the pause before an ended worker runs again
	Cmd: func(it keep.Item[string]) proc.Cmd {
		return proc.Cmd{Path: worker, Args: []string{it.Key, it.Value}, Env: proc.Bare(),
			Timeout: 24 * time.Hour, MaxOutput: 1 << 20, Grace: 10 * time.Second}
	},
	Ended: func(key string, err error) { fmt.Println(key, "ended:", err) },
})
fmt.Println(err)
```

`Set` isn't a set: it's the list, how often to read it, and how to run each child. `ListError`, when
you set it, is given the error of a list that couldn't be read. A `Stdout` or `Stderr` writer in the
`Cmd` gets the child's output.

Each start is one `proc.Run`, so its `Timeout` and `MaxOutput` hold over a child's whole run:
it is ended at its `Timeout`, and once it has written `MaxOutput` bytes to one stream, writer or
not, and then run again after `Again`. A child that logs without end is ended at `MaxOutput`. A
`Stdout` or `Stderr` writer that blocks holds its child's end, and so `Keep`'s next read and its
return, until it returns.

Keep returns once `ctx` ends, after every child has ended, and refuses a `Set` with `Every` not
above zero, `Again` below zero, or no `Items` or `Cmd` before any child starts.

What keep holds:

- A list that cannot be read leaves the running children as they are: an error from `Items`, a
  panic in it, a list that names a key twice, and one with a value `==` cannot compare (an
  interface value holding a slice, map or func) end nothing and start nothing.
- One child's crash, panic or kill ends no other, and a panic in `Cmd` ends only that start.
- An item that leaves the list has its child ended at the first read that does not list it.
- When `ctx` ends, `Keep` ends every child and waits for each before it returns.
- A child whose program `proc` could not end, its tree out of reach of any signal (`proc`'s
  `WhyUnkillable`, as after sudo), holds its key: no child of that key starts again while `Keep`
  runs, as keep cannot tell when that program ends. Its end, and `Keep`'s return, match `ErrRunsOn`.

`Ended` is given each end of a child: `Exited` for its program's own exit, whatever the code, and
for its death by a signal go-proc did not send, when that is all `proc.Run`'s error says; or
`proc.Run`'s error, which matches `ErrLeft` or `ErrChanged` when keep ended it for its item.

Where `proc.Holds` refuses the `Cmd`'s `Grace` with `proc.ErrNoGrace`, keep runs it with `Grace`
0, and the child is ended at once. On Windows that is a child without `Terminal`; on Linux and
macOS every child is sent the stop signal and killed after its `Grace`.
