//go:build darwin || linux

package awake

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// forever is the helper run's Timeout, which proc requires: a hold has no bound but its pid, its
// release and its ctx, and a hundred years is none a caller meets.
const forever = 100 * 365 * 24 * time.Hour

// maxOutput is what proc keeps of each of the helper's streams. A helper writes one line to stdout
// at most, and a failure's message is short.
const maxOutput = 4096

// OutlivesCaller is whether a hold outlives a caller of Hold that exits before its pid ends,
// without a release. It is true here: the helper runs on once the caller is gone, until the pid
// ends. A caller that exits before its pid reads it, and reports the machine unheld once it has
// exited where OutlivesCaller is false.
const OutlivesCaller = true

// start checks the pid names a process, and runs this system's helper for it.
func start(ctx context.Context, pid int) (*holding, error) {
	argv, err := helper(pid)
	if err != nil {
		return nil, err
	}
	return run(ctx, pid, argv, helperSays)
}

// run runs the helper argv through proc for pid, until it exits, the hold is ended or ctx ends.
// When says, the helper writes to stdout once the system holds, and run returns once it has: a
// helper that ends before it writes was refused by the system, and run gives errNoWay wrapping its
// end, or ctx's cause when ctx ended first. Without says, run returns at once.
func run(ctx context.Context, pid int, argv []string, says bool) (*holding, error) {
	if _, err := proc.StartOf(pid); err != nil {
		return nil, fmt.Errorf("awake: pid %d: %w", pid, err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	h := newHolding(cancel)
	cmd := proc.Cmd{Path: argv[0], Args: argv[1:], Dir: proc.NeutralDir(), Timeout: forever, MaxOutput: maxOutput}
	held := make(chan struct{})
	if says {
		cmd.Stdout = &saidWriter{said: held}
	} else {
		close(held)
	}
	go func() {
		defer close(h.done)
		defer cancel()
		res, err := proc.Run(runCtx, cmd)
		h.err = ended(argv[0], res, err)
	}()
	select {
	case <-held:
		return h, nil
	case <-h.done:
	}
	select {
	case <-held: // it held, and ended as soon: release gives how it ended
		return h, nil
	default:
	}
	switch {
	case h.err != nil:
		return nil, fmt.Errorf("%w: the system refused the hold: %w", errNoWay, h.err)
	case ctx.Err() != nil:
		return nil, fmt.Errorf("awake: %w", context.Cause(ctx))
	default:
		return nil, fmt.Errorf("%w: %s ended before it held", errNoWay, argv[0])
	}
}

// saidWriter closes said at the first byte it is given, and keeps none.
type saidWriter struct {
	once sync.Once
	said chan struct{}
}

func (w *saidWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		w.once.Do(func() { close(w.said) })
	}
	return len(p), nil
}

// ended is how a helper's run ended, as release gives it: nil for its own exit with code 0, the
// pid's end, and for the end the hold asked for, proc's WhyCancelled; any other end is an error
// naming the helper, with what it wrote to stderr.
func ended(path string, res proc.Result, err error) error {
	var e proc.Ended
	switch {
	case err == nil && res.Code == 0:
		return nil
	case errors.As(err, &e) && e.Why == proc.WhyCancelled:
		return nil
	case err != nil:
		return fmt.Errorf("awake: %s: %w", path, err)
	default:
		return fmt.Errorf("awake: %s exited %d: %s", path, res.Code, bytes.TrimSpace(res.Stderr))
	}
}

// isFile is whether path is a regular file, as a helper's fixed path must be.
func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}
