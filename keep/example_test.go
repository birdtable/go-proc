package keep_test

import (
	"context"
	"fmt"
	"time"

	"github.com/birdtable/go-proc/keep"
	"github.com/birdtable/go-proc/proc"
)

// Keep one worker running for each entry of a list, read again every 5 seconds. A worker whose
// entry leaves the list or changes is ended, and one that ends by itself runs again a second
// later. The quick start of keep's README is this body; it is compiled, not run, as worker is
// a program of the reader's.
func ExampleKeep() {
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
}
