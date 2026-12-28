//go:build unix

package proc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: the lock a fork holds, and the errnos of an exec, which package os does not give
	"time"
)

// lockHeld is how long the replace-locked helper holds syscall.ForkLock once its Replace is called: a
// Replace that takes no lock has execed long before.
const lockHeld = time.Second

// replaceModes runs the helper modes of the Replace rows, and says whether mode and args are one. A
// Replace ends the program that calls it, so no row calls one that can succeed in the test binary. Each
// line is ended by a newline:
//
//   - replace-say <environ>: writes "from " and its own pid, and replaces itself by replaced-say with
//     the arguments replacedArgs, and the environment replacedEnv gives for the word environ.
//   - replaced-say [<arg>...]: writes "pid " and its own pid, "args " and its os.Args, and "env " and
//     its environment, each list quoted.
//   - replace-hold: replaces itself by pid-hold.
//   - replace-umask: narrows its umask by 077 and replaces itself by replaced-umask.
//   - replaced-umask: writes its own mask, as umask-read does, then starts umask-read with its own
//     stdout, and waits for it.
//   - replace-locked: takes syscall.ForkLock as a maker of descriptors does, read-held, calls Replace by
//     replaced-line from another goroutine, writes "held" lockHeld later, and only then lets go.
//   - replaced-line: writes "replaced".
//   - replace-fails <dir>: calls Replace with each program of replaceFaults, made in dir, none of which
//     can be execed, and writes a line for each: its name, and which of the errors it matched. Then it
//     starts replaced-line, waits for it, and writes "still here".
func replaceModes(mode string, args []string) (int, bool) {
	switch {
	case mode == "replace-say" && len(args) == 1:
		if code := wrote(fmt.Fprintf(os.Stdout, "from %d\n", os.Getpid())); code != 0 {
			return code, true
		}
		return wrote(0, replacedBy(replacedEnv(args[0]), "replaced-say", replacedArgs()...)), true
	case mode == "replaced-say":
		return wrote(fmt.Fprintf(os.Stdout, "pid %d\nargs %q\nenv %q\n", os.Getpid(), os.Args, os.Environ())), true
	case mode == "replace-hold" && len(args) == 0:
		return wrote(0, replacedBy(Bare("GORACE"), "pid-hold")), true
	case mode == "replace-umask" && len(args) == 0:
		return wrote(0, errors.Join(NarrowUmaskBy(0o077), replacedBy(Bare("GORACE"), "replaced-umask"))), true
	case mode == "replaced-umask" && len(args) == 0:
		if code := umaskLine(); code != 0 {
			return code, true
		}
		return wrote(0, helped("umask-read")), true
	case mode == "replace-locked" && len(args) == 0:
		return wrote(0, replaceLocked()), true
	case mode == "replaced-line" && len(args) == 0:
		return wrote(os.Stdout.WriteString("replaced\n")), true
	case mode == "replace-fails" && len(args) == 1:
		return wrote(0, replaceFails(args[0])), true
	}
	return 0, false
}

// replacedArgs is what replace-say gives its program after the mode: an argument with a space, an empty
// one, one that reads as an option and one a shell would read.
func replacedArgs() []string { return []string{"an argument", "", "--flag", "$HOME;*"} }

// replacedEnv is the environ replace-say gives Replace: nil for "nil", an empty list for "empty", and for
// "twice" Bare's with GORACE and two names after it, the first given twice.
func replacedEnv(word string) []string {
	switch word {
	case "nil":
		return nil
	case "empty":
		return []string{}
	}
	return append(Bare("GORACE"), "PROC_TWICE=first", "PROC_ONCE=once", "PROC_TWICE=last")
}

// replacedBy replaces this helper by the helper of mode, and gives why it did not.
func replacedBy(environ []string, mode string, args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("replacing the helper: %w", err)
	}
	return Replace(exe, append([]string{helperMode + mode}, args...), environ)
}

// helped starts the helper of mode with this helper's stdout and stderr, and waits for it.
func helped(mode string, args ...string) error {
	child, err := helping(mode, args...)
	if err != nil {
		return err
	}
	if err := child.Wait(); err != nil {
		return fmt.Errorf("the %s helper: %w", mode, err)
	}
	return nil
}

// replaceLocked is the replace-locked helper. The lock is let go by the goroutine that took it, which
// waits on a timer alone: nothing says from outside that a call waits for a lock.
func replaceLocked() error {
	syscall.ForkLock.RLock()
	failed := make(chan error, 1)
	go func() { failed <- replacedBy(Bare("GORACE"), "replaced-line") }()
	<-time.NewTimer(lockHeld).C
	err := told(os.Stdout.WriteString("held\n"))
	syscall.ForkLock.RUnlock()
	return errors.Join(err, <-failed)
}

// replaceFault is a program no exec takes: its name, its path, and its arguments.
type replaceFault struct {
	name, path string
	args       []string
}

// replaceFaults makes in dir a program for each fault: none at the path, a file with no execute bit, a
// file that is no program, and this binary with an argument longer than a system passes on.
func replaceFaults(dir string) ([]replaceFault, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("replace-fails: %w", err)
	}
	plain, text := filepath.Join(dir, "plain"), filepath.Join(dir, "text")
	if err := errors.Join(os.WriteFile(plain, []byte("no program\n"), 0o600), os.WriteFile(text, []byte("no program\n"), 0o700)); err != nil {
		return nil, err
	}
	return []replaceFault{
		{"missing", filepath.Join(dir, "missing"), nil},
		{"plain", plain, nil},
		{"text", text, nil},
		{"long", exe, []string{helperMode + "replaced-line", strings.Repeat("x", 8<<20)}},
	}, nil
}

// replaceFails is the replace-fails helper.
func replaceFails(dir string) error {
	faults, err := replaceFaults(dir)
	if err != nil {
		return err
	}
	for _, f := range faults {
		err := Replace(f.path, f.args, Bare("GORACE"))
		var matched []string
		for _, m := range []struct {
			name string
			err  error
		}{
			{"ErrRefused", ErrRefused},
			{"ErrNotStarted", ErrNotStarted},
			{"ErrNotExist", fs.ErrNotExist},
			{"ErrPermission", fs.ErrPermission},
			{"ENOENT", syscall.ENOENT},
			{"EACCES", syscall.EACCES},
			{"ENOEXEC", syscall.ENOEXEC},
			{"E2BIG", syscall.E2BIG},
		} {
			if errors.Is(err, m.err) {
				matched = append(matched, m.name)
			}
		}
		if err := told(fmt.Fprintf(os.Stdout, "%s: %s\n", f.name, strings.Join(matched, " "))); err != nil {
			return err
		}
	}
	return errors.Join(helped("replaced-line"), told(os.Stdout.WriteString("still here\n")))
}
