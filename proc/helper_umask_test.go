//go:build unix

package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall" //nolint:depguard // arch.ports.23: the umask, which package os does not give
)

// umaskCallers is how many goroutines call NarrowUmask over and over in the umask-callers and
// umask-files helpers, umaskChildren how many children the first starts meanwhile, and umaskFiles how
// many files the second makes: the calls run without a pause, so a good part of either falls between
// one call's two sets.
const (
	umaskCallers  = 4
	umaskChildren = 16
	umaskFiles    = 400
)

// umaskModes runs the helper modes of the NarrowUmask rows, and says whether mode and args are one.
// A umask is the whole process's, so no row sets one in the test binary. Each mask and mode is
// written in octal, four digits, each line ended by a newline:
//
//   - umask-narrow <from> <dir>: sets its own mask to from, calls NarrowUmask, makes a file and a
//     folder in dir asking for every right, and writes "file " and "folder ", each with what it was
//     given, and "mask " and its own mask.
//   - umask-child <from> <how>: sets its own mask to from, calls NarrowUmask, and starts umask-read,
//     by Run where how is "run" and by Start where it is "start", whose stdout is this helper's.
//   - umask-read: writes "mask " and its own mask.
//   - umask-callers <from>: sets its own mask to from, calls NarrowUmask, then goes on calling it from
//     umaskCallers goroutines at once while it starts umaskChildren umask-read helpers, one after
//     another, with its own stdout; then writes "mask " and its own mask.
//   - umask-files <from> <dir>: sets its own mask to from, and calls NarrowUmask from one goroutine
//     over and over while it makes umaskFiles files in dir asking for 0666; then writes "rights " and
//     every right any of them was given.
//   - umask-by <from> <by>: sets its own mask to from, calls NarrowUmaskBy with by, a number in octal
//     too, writes "refused" where that gives an error, and then "mask " and its own mask.
//   - umask-replace <from>: sets its own mask to from, starts replace-umask with its own stdout and
//     waits for it, then writes "mask " and its own mask.
func umaskModes(mode string, args []string) (int, bool) {
	if mode == "umask-read" && len(args) == 0 {
		return umaskLine(), true
	}
	if len(args) == 0 {
		return 0, false
	}
	var run func() error
	switch {
	case mode == "umask-narrow" && len(args) == 2:
		run = func() error { return umaskNarrow(args[1]) }
	case mode == "umask-child" && len(args) == 2:
		run = func() error { return umaskChild(args[1]) }
	case mode == "umask-callers" && len(args) == 1:
		run = umaskCalled
	case mode == "umask-files" && len(args) == 2:
		run = func() error { return umaskMade(args[1]) }
	case mode == "umask-by" && len(args) == 2:
		run = func() error { return umaskBy(args[1]) }
	case mode == "umask-replace" && len(args) == 1:
		run = func() error {
			return errors.Join(helped("replace-umask"), told(fmt.Fprintf(os.Stdout, "mask %04o\n", ownUmask())))
		}
	default:
		return 0, false
	}
	from, err := strconv.ParseUint(args[0], 8, 9)
	if err != nil {
		return wrote(0, err), true
	}
	syscall.Umask(int(from)) //nolint:forbidigo // supply.intake.6: the ban is on a umask set around a socket's bind; this helper sets its own, for the NarrowUmask rows
	return wrote(0, run()), true
}

// ownUmask is this process's mask, read as narrowUmask reads it, for a helper with nothing else
// running.
func ownUmask() int {
	mask := syscall.Umask(0o777) //nolint:forbidigo // supply.intake.6: the ban is on a umask set around a socket's bind; this helper sets its own, for the NarrowUmask rows
	syscall.Umask(mask)          //nolint:forbidigo // supply.intake.6: as above
	return mask
}

// umaskLine writes this process's mask, as umask-read does.
func umaskLine() int { return wrote(fmt.Fprintf(os.Stdout, "mask %04o\n", ownUmask())) }

// told is why a write to stdout failed, and nil if it did not.
func told(_ int, err error) error {
	if err != nil {
		return fmt.Errorf("writing to stdout: %w", err)
	}
	return nil
}

// umaskBy is the umask-by helper, once its mask is set.
func umaskBy(by string) error {
	mask, err := strconv.ParseUint(by, 8, 32)
	if err != nil {
		return fmt.Errorf("umask-by: %w", err)
	}
	said := ""
	if NarrowUmaskBy(os.FileMode(mask)) != nil {
		said = "refused\n"
	}
	return told(fmt.Fprintf(os.Stdout, "%smask %04o\n", said, ownUmask()))
}

// umaskNarrow is the umask-narrow helper, once its mask is set.
func umaskNarrow(dir string) error {
	NarrowUmask()
	file, folder := filepath.Join(dir, "file"), filepath.Join(dir, "folder")
	if err := errors.Join(os.WriteFile(file, nil, 0o777), os.Mkdir(folder, 0o777)); err != nil {
		return err
	}
	f, errF := os.Stat(file)
	d, errD := os.Stat(folder)
	if err := errors.Join(errF, errD); err != nil {
		return err
	}
	return told(fmt.Fprintf(os.Stdout, "file %04o\nfolder %04o\nmask %04o\n", f.Mode().Perm(), d.Mode().Perm(), ownUmask()))
}

// umaskChild is the umask-child helper, once its mask is set.
func umaskChild(how string) error {
	NarrowUmask()
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("umask-child: %w", err)
	}
	args := []string{helperMode + "umask-read"}
	switch how {
	case "run":
		res, err := Run(context.Background(), Cmd{Path: exe, Args: args, Env: Bare("GORACE"), Timeout: longEnough, MaxOutput: 1 << 20})
		if err != nil {
			return err
		}
		return told(os.Stdout.Write(res.Stdout))
	case "start":
		tree, err := Start(Detached{Path: exe, Args: args, Env: Bare("GORACE"), Output: os.Stdout})
		if err != nil {
			return err
		}
		_, err = tree.Leader.Wait()
		return err
	}
	return fmt.Errorf("umask-child: how %q is neither run nor start", how)
}

// umaskCalling calls NarrowUmask from n goroutines, over and over, while during runs, and gives what
// during gives once each has stopped.
func umaskCalling(n int, during func() error) error {
	var over atomic.Bool
	var callers sync.WaitGroup
	for range n {
		callers.Go(func() {
			for !over.Load() {
				NarrowUmask()
			}
		})
	}
	err := during()
	over.Store(true)
	callers.Wait()
	return err
}

// umaskCalled is the umask-callers helper, once its mask is set.
func umaskCalled() error {
	NarrowUmask()
	err := umaskCalling(umaskCallers, func() error {
		for range umaskChildren {
			child, err := helping("umask-read")
			if err != nil {
				return err
			}
			if err := child.Wait(); err != nil {
				return fmt.Errorf("umask-callers: a child: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return told(fmt.Fprintf(os.Stdout, "mask %04o\n", ownUmask()))
}

// umaskMade is the umask-files helper, once its mask is set.
func umaskMade(dir string) error {
	var given os.FileMode
	err := umaskCalling(1, func() error {
		for i := range umaskFiles {
			f, err := os.OpenFile(filepath.Join(dir, strconv.Itoa(i)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
			if err != nil {
				return fmt.Errorf("umask-files: %w", err)
			}
			info, err := f.Stat()
			if err := errors.Join(err, f.Close()); err != nil {
				return err
			}
			given |= info.Mode().Perm()
		}
		return nil
	})
	if err != nil {
		return err
	}
	return told(fmt.Fprintf(os.Stdout, "rights %04o\n", given))
}
