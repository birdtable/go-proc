//go:build darwin || linux

package awake

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/birdtable/go-proc/proc"
)

// forever is the helper run's Timeout, which proc requires: a hold has no bound but its pid, its
// release and its ctx, and a hundred years is none a caller meets.
const forever = 100 * 365 * 24 * time.Hour

// maxOutput is what proc keeps of each of the helper's streams. Neither helper writes to stdout,
// and a failure's message is short.
const maxOutput = 4096

// start checks the pid names a process, and runs this system's helper for it through proc until
// the helper exits, the hold is ended or ctx ends.
func start(ctx context.Context, pid int) (*holding, error) {
	argv, err := helper(pid)
	if err != nil {
		return nil, err
	}
	if _, err := proc.StartOf(pid); err != nil {
		return nil, fmt.Errorf("awake: pid %d: %w", pid, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	h := newHolding(cancel)
	go func() {
		defer close(h.done)
		defer cancel()
		res, err := proc.Run(ctx, proc.Cmd{
			Path:      argv[0],
			Args:      argv[1:],
			Dir:       proc.NeutralDir(),
			Timeout:   forever,
			MaxOutput: maxOutput,
		})
		h.err = ended(argv[0], res, err)
	}()
	return h, nil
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
