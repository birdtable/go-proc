package proc

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// TestStopContextEndsWithItsParent: a parent's cancel ends StopContext's context, with the parent's
// error, and no signal is sent.
//
// What it costs when this fails: a caller that ends its work by its own context, not by a signal, is
// left waiting on a context that never ends.
func TestStopContextEndsWithItsParent(t *testing.T) {
	t.Parallel()
	parent, cancel := context.WithCancel(context.Background())
	ctx, stop := StopContext(parent)
	defer stop()
	if err := ctx.Err(); err != nil {
		t.Fatalf("StopContext's context before any cancel: %v, want none", err)
	}
	cancel()
	within(t, "the context's end", func() { <-ctx.Done() })
	if err := ctx.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("StopContext's context once its parent is cancelled: %v, want context.Canceled", err)
	}
}

// TestStopContextLeavesAnIgnoredSignalIgnored: in a helper that ignores every stop signal, as nohup
// ignores SIGHUP, each is still ignored once StopContext has made its context. A Notify of one
// would end its ignore, and one of none, which signal.NotifyContext takes as every signal, would end
// them all.
//
// What it costs when this fails: a program run under nohup is stopped by the hangup nohup was meant
// to keep from it.
func TestStopContextLeavesAnIgnoredSignalIgnored(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	c := &process{Path: exe, Args: []string{exe, helperMode + "stop-ignored"}, Stdout: &out, Stderr: &errs}
	if err := startTestProcess(c); err != nil {
		t.Fatal(err)
	}
	within(t, "the stop-ignored helper", func() { err = c.Wait() })
	if err != nil {
		t.Fatalf("the stop-ignored helper: %v, wrote %q and %q", err, out.String(), errs.String())
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != len(stopSignals()) {
		t.Fatalf("the stop-ignored helper wrote %q, want a line for each of %v", out.String(), stopSignals())
	}
	for _, line := range lines {
		if !strings.HasSuffix(line, ": true") {
			t.Errorf("an ignored stop signal once StopContext made its context: %q, want still ignored", line)
		}
	}
}
