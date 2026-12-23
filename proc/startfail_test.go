package proc

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"
)

// errBadExeFormat is Windows's ERROR_BAD_EXE_FORMAT (193) and errExeMachineMismatch its
// ERROR_EXE_MACHINE_TYPE_MISMATCH (216), spelled by their numbers so this file builds on every
// system: x/sys/windows's names build on Windows alone. A non-PE file is 193 on a host that loads
// its own machine, and 216 on one that loads another machine's images through emulation (a host
// whose loader reads the bytes as an image for a machine it does not run natively); both are the
// start's own refusal to run the file.
var (
	errBadExeFormat       = syscall.Errno(193)
	errExeMachineMismatch = syscall.Errno(216)
)

// hostGOOS is the system this test runs on, as runtime.GOOS names it: the one place the test reads it.
func hostGOOS() string {
	return runtime.GOOS //nolint:forbidigo // arch.ports.1: a start's cause and the file name that reaches the start are the system's own
}

// TestAProgramThatCannotStartIsRefusedWithTheSystemsErrorInside: Run, Start and Foreground of a
// program that cannot be started are refused on every system: the error matches ErrRefused and the
// system's own, and neither ErrNotHeld nor an Ended; Run's and Foreground's Code is -1, Run gives no
// output and no peak, and Start no tree. A Path that names no file matches fs.ErrNotExist. On Unix a
// script of mode 0600 matches fs.ErrPermission, and a file that is no program ENOEXEC; on Windows,
// where mode bits stop no exec, a .exe that is no PE file matches ERROR_BAD_EXE_FORMAT or, on a host
// that emulates another machine, ERROR_EXE_MACHINE_TYPE_MISMATCH.
//
// What it costs when this fails: a caller that runs a program again only where it never ran reads a
// start that failed as a run that did, or one that maps ErrNotHeld to this host blames the host for a
// path of its own.
func TestAProgramThatCannotStartIsRefusedWithTheSystemsErrorInside(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	type row struct {
		what, path string
		causes     []error
	}
	// On Windows Run reads a program's name before any start, and refuses one that is no .exe or .com
	// (ErrNotProgram), so each row names its file through FileName.
	goos := hostGOOS()
	file := func(name, body string, mode os.FileMode) string {
		path := filepath.Join(dir, FileName(goos, name))
		if err := writeHeld(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	rows := []row{{"a path that is not there", filepath.Join(dir, FileName(goos, "absent")), []error{fs.ErrNotExist}}}
	if goos == "windows" {
		rows = append(rows, row{"a .exe that is no PE file", file("nope", "this is no PE file\n", 0o700), []error{errBadExeFormat, errExeMachineMismatch}})
	} else {
		rows = append(rows,
			row{"a file with no execute bit", file("noexec", "#!/bin/sh\nexit 0\n", 0o600), []error{fs.ErrPermission}},
			row{"a file that is no program", file("nope", "no program\n", 0o700), []error{syscall.ENOEXEC}})
	}
	for _, r := range rows {
		refused := func(call string, err error) {
			t.Helper()
			if !slices.ContainsFunc(r.causes, func(c error) bool { return errors.Is(err, c) }) {
				t.Errorf("%s of %s: %v, want an error matching one of %v", call, r.what, err, r.causes)
			}
			if !errors.Is(err, ErrRefused) || errors.Is(err, ErrNotHeld) {
				t.Errorf("%s of %s: %v, want it to match ErrRefused and not ErrNotHeld", call, r.what, err)
			}
			if _, ok := errors.AsType[Ended](err); ok {
				t.Errorf("%s of %s: %v is an Ended, want a refusal", call, r.what, err)
			}
		}
		c := helperCmd(t, "none")
		c.Path = r.path
		res, err := Run(t.Context(), c)
		refused("Run", err)
		if res.Code != -1 || res.PeakRead || len(res.Stdout)+len(res.Stderr) != 0 {
			t.Errorf("Run of %s: Code %d, PeakRead %v, output %q and %q, want Code -1, no peak and no output", r.what, res.Code, res.PeakRead, res.Stdout, res.Stderr)
		}
		tree, err := Start(Detached{Path: r.path, Dir: dir})
		refused("Start", err)
		if tree != (Tree{}) {
			t.Errorf("Start of %s gave the tree %+v, want none", r.what, tree)
		}
		fore, err := Foreground(t.Context(), Fore{Path: r.path, Dir: dir})
		refused("Foreground", err)
		if fore.Code != -1 || fore.End != EndNone {
			t.Errorf("Foreground of %s: %+v, want Code -1 and EndNone", r.what, fore)
		}
	}
}

// TestARunWhoseCtxEndedBeforeItsStartIsCutNotRefused: a Run by a ctx already ended, of a program that
// is there and of one that is not, is an Ended with Code -1, and does not match ErrRefused.
//
// What it costs when this fails: a caller whose own ctx ended is told that its Cmd was refused.
func TestARunWhoseCtxEndedBeforeItsStartIsCutNotRefused(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	there := helperCmd(t, "none")
	absent := there
	absent.Path = filepath.Join(t.TempDir(), FileName(hostGOOS(), "absent"))
	for _, c := range []Cmd{there, absent} {
		res, err := Run(ctx, c)
		if _, ok := errors.AsType[Ended](err); !ok || errors.Is(err, ErrRefused) || res.Code != -1 {
			t.Errorf("Run of %s by a ctx already ended: %v, Code %d, want an Ended, not ErrRefused, and Code -1", c.Path, err, res.Code)
		}
	}
}
