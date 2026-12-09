//go:build unix

package proc

import (
	"bufio"
	"os"
	"os/signal"
	"slices"
	"syscall" //nolint:depguard // arch.ports.23: the rows send each stop signal by kill, as signalPid takes it
	"testing"
)

// sigTerm is SIGTERM, which the rows send and read.
const sigTerm = syscall.SIGTERM //nolint:forbidigo // go.concurrency.4: the rows prove the SIGTERM StopContext heeds

// upHelper starts the helper mode, as a test starts one, and gives it once it has written "up",
// with the rest of its stdout to read. It is killed and reaped at the test's end, if it has not
// been.
func upHelper(t *testing.T, mode string) (*process, *bufio.Scanner) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := &process{Path: exe, Args: []string{exe, helperMode + mode}}
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := startTestProcess(c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if c.ProcessState == nil {
			_ = signalPid(syscall.Kill, c.Process.Pid, syscall.SIGKILL)
			_ = c.Wait()
		}
	})
	lines := bufio.NewScanner(out)
	var up string
	within(t, "the "+mode+" helper's up", func() {
		if lines.Scan() {
			up = lines.Text()
		}
	})
	if up != "up" {
		t.Fatalf("the %s helper wrote %q, want up", mode, up)
	}
	return c, lines
}

// TestStopContextEndsOnEachStopSignal: SIGINT, SIGTERM and SIGHUP, each sent to a helper that holds
// StopContext's context, end the context, and the helper exits 0 by itself, saying so.
//
// What it costs when this fails: a program stopped by Ctrl+C, by kill or by its terminal's hangup
// dies with its work unsaved, or never stops.
func TestStopContextEndsOnEachStopSignal(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGINT, sigTerm, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			c, lines := upHelper(t, "stop-ctx")
			if err := signalPid(syscall.Kill, c.Process.Pid, sig); err != nil {
				t.Fatal(err)
			}
			var said string
			var err error
			within(t, "the stop-ctx helper's end", func() {
				if lines.Scan() {
					said = lines.Text()
				}
				err = c.Wait()
			})
			if said != "ended" || err != nil {
				t.Fatalf("a helper sent %v: wrote %q and ended %v, want ended and exit 0", sig, said, err)
			}
		})
	}
}

// TestStopContextsStopGivesASignalBackItsDefault: a helper that has called StopContext's stop is
// ended by the SIGTERM it is sent next, by the signal, as a process with no handler is.
//
// What it costs when this fails: a program that has stopped watching for a stop still swallows
// the second Ctrl+C or kill, and cannot be stopped short of SIGKILL.
func TestStopContextsStopGivesASignalBackItsDefault(t *testing.T) {
	t.Parallel()
	c, _ := upHelper(t, "stop-release")
	if err := signalPid(syscall.Kill, c.Process.Pid, sigTerm); err != nil {
		t.Fatal(err)
	}
	var err error
	within(t, "the stop-release helper's end", func() { err = c.Wait() })
	status, ok := c.ProcessState.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != sigTerm {
		t.Fatalf("a helper sent SIGTERM after StopContext's stop: %v, want it ended by SIGTERM", err)
	}
}

// TestForegroundForwardsTheStopSignalsAndSIGQUIT: the stop signals are SIGINT, SIGTERM and SIGHUP,
// as StopContext's doc lists them, and Foreground's default Forward is those and SIGQUIT, less what
// this process ignores, so the two sets cannot drift apart.
//
// What it costs when this fails: a signal that stops a program no longer reaches the tree it runs
// in the foreground, or the docs list a set the code does not heed.
func TestForegroundForwardsTheStopSignalsAndSIGQUIT(t *testing.T) {
	t.Parallel()
	if want := []os.Signal{syscall.SIGINT, sigTerm, syscall.SIGHUP}; !slices.Equal(stopSignals(), want) {
		t.Fatalf("the stop signals: %v, want %v", stopSignals(), want)
	}
	var want []os.Signal
	for _, s := range append(stopSignals(), syscall.SIGQUIT) {
		if !signal.Ignored(s) {
			want = append(want, s)
		}
	}
	if got := forwardOf(nil); !slices.Equal(got, want) {
		t.Fatalf("Foreground's default Forward: %v, want the stop signals and SIGQUIT, less the ignored: %v", got, want)
	}
}
