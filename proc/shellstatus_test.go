package proc

import (
	"context"
	"errors"
	"os"
	"testing"
)

// TestShellStatusOfARunWithNoEndOfItsOwnIsMinusOne: a Run refused for its Timeout, and a Foreground
// on a context already ended, read End EndNone and ShellStatus -1, the status no shell gives: no
// program ran.
//
// What it costs when this fails: a run that ran nothing reads as a program that exited with a status,
// 0 among them.
func TestShellStatusOfARunWithNoEndOfItsOwnIsMinusOne(t *testing.T) {
	t.Parallel()
	refused := helperCmd(t, "exit-code", "0")
	refused.Timeout = 0
	res, err := Run(t.Context(), refused)
	if !errors.Is(err, ErrRefused) || res.End != EndNone || res.ShellStatus() != -1 {
		t.Errorf("a run refused for its Timeout: %v, End %q, ShellStatus %d, want ErrRefused, EndNone and -1", err, res.End, res.ShellStatus())
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	fore, err := Foreground(ctx, Fore{Path: exe, Args: []string{helperMode + "exit-code", "0"}, Forward: []os.Signal{}})
	if !errors.Is(err, context.Canceled) || fore.End != EndNone || fore.ShellStatus() != -1 {
		t.Errorf("a Foreground on an ended context: %v, End %q, ShellStatus %d, want context.Canceled, EndNone and -1", err, fore.End, fore.ShellStatus())
	}
}
