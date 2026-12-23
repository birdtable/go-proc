//go:build darwin

package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/birdtable/go-proc/proc"
	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the disk's name of a folder is asked by F_GETPATH, which syscall gives no call for
)

// darwinKernel is the kernel the macOS block asks, through package syscall.
// bound is 0 but in a test of the package, which shortens the dry run's
// timeout to run its end by the bound; chld is nil but in a test, which
// stands in for the runtime's SIGCHLD to run a dry run whose exit is never
// signalled. dryRun takes each only under testing.Testing().
type darwinKernel struct {
	bound time.Duration
	chld  <-chan os.Signal
}

// closeAtExec marks each descriptor /dev/fd names from fd up to close at exec, read by its names alone: os.ReadDir stats each
// and leaves out one whose stat says EBADF, as it says now and then of one held open while other goroutines look up /dev/fd.
// The listing's own descriptor is closed by the time it is marked, and marking a closed one does nothing.
func (darwinKernel) closeAtExec(fd int) error {
	dir, err := os.Open("/dev/fd")
	if err != nil {
		return err
	}
	names, err := dir.Readdirnames(-1)
	switch err = errors.Join(err, dir.Close()); {
	case err != nil:
		return err
	case len(names) < 3:
		return errors.New("/dev/fd lists fewer than the three standard streams, so the descriptors open cannot be told")
	}
	for _, name := range names {
		n, err := strconv.Atoi(name)
		if err != nil {
			return errors.New("/dev/fd lists " + strconv.Quote(name) + ", which is not a descriptor")
		}
		if n >= fd {
			syscall.CloseOnExec(n)
		}
	}
	return nil
}

func (darwinKernel) stdioFamilies() ([3]int, error) {
	return socketFamilies(func(fd int) (int, error) {
		sa, err := syscall.Getsockname(fd)
		if err != nil {
			return 0, err
		}
		switch sa.(type) {
		case *syscall.SockaddrUnix:
			return syscall.AF_UNIX, nil
		case *syscall.SockaddrInet4:
			return syscall.AF_INET, nil
		case *syscall.SockaddrInet6:
			return syscall.AF_INET6, nil
		}
		return -1, nil
	})
}

func (darwinKernel) exec(prog string, argv, env []string) error {
	return spawnExec(syscall.Exec, spawnCloexecDefault, prog, argv, env) //nolint:forbidigo // the block's own exec: syscall.Exec only puts the open-file limit back, for no path, and posix_spawn execs
}

func (darwinKernel) execInheriting(prog string, argv, env []string) error {
	return spawnExec(syscall.Exec, 0, prog, argv, env) //nolint:forbidigo // as exec's
}

// folderName is fcntl(2) with F_GETPATH of the folder, opened for reading: the path the disk gives it,
// in the letters it was made with. golang.org/x/sys has no call of its own for F_GETPATH, so the
// buffer goes through FcntlFstore. That needs v0.49.0 or later, which hands the kernel the pointer as
// one; v0.47.0 and v0.48.0 made it a number a call earlier, which is not safe for a buffer on the
// stack. The buffer is PATH_MAX bytes, the most the kernel writes, and more than the Fstore_t it is
// given as. No name on the path may be a link, O_NOFOLLOW_ANY: a folder is asked by its real path, so
// one there was put there since, and the name told would be another folder's.
func (darwinKernel) folderName(path string) (name string, err error) {
	dir, err := os.OpenFile(path, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW_ANY, 0) //nolint:gosec // G304: the folder its caller grants is what this opens, and no byte of it is read
	if err != nil {
		return "", fmt.Errorf("opening it for reading: %w", err)
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	var buf [unix.PathMax]byte
	if err := unix.FcntlFstore(dir.Fd(), unix.F_GETPATH, (*unix.Fstore_t)(unsafe.Pointer(&buf))); err != nil { //nolint:gosec // G103: the call takes it
		return "", fmt.Errorf("fcntl(2) with F_GETPATH: %w", err)
	}
	var ended bool
	name, _, ended = strings.Cut(string(buf[:]), "\x00")
	if !ended || name == "" {
		return "", errors.New("fcntl(2) with F_GETPATH gave no name")
	}
	return name, nil
}

// nullDevice asks isNull of the null device's own name.
func (darwinKernel) nullDevice() error { return isNull(nullPath) }

// errNotNull is a name that is there, but is not the null device.
var errNotNull = errors.New("it is not the null device, the character device 3:2")

// isNull is nil when name is the null device, by lstat(2), so a link to it is not. It opens nothing: the
// profile grants the device by its name, never by a descriptor.
func isNull(name string) error {
	var st unix.Stat_t
	err := unix.Lstat(name, &st)
	if err == nil && (st.Mode&unix.S_IFMT != unix.S_IFCHR || st.Rdev != 3<<24|2) {
		err = errNotNull
	}
	if err != nil {
		return &os.PathError{Op: "lstat", Path: name, Err: err}
	}
	return nil
}

// Bounds of the dry run: sandbox-exec sets a profile and runs macNoop, and
// what it writes is its reason for a profile it refused.
const (
	dryRunTimeout = 10 * time.Second
	dryRunOutput  = 4096
)

// dryRun runs path through proc, the runner, in a tree of its own that ends
// with it, with no environment, so nothing of this process's reaches the
// sandbox, bounded by dryRunTimeout, its Drain too, and dryRunOutput. A dry run that ran and
// was ended, by its bound, its output cap or a signal, is code -1 with what it
// wrote, not an error: proc gives each as one, and the error is kept for a
// dry run that could not be run.
//
// The dry run's exit sends this process SIGCHLD, and the exec follows its wait. A SIGCHLD still
// pending at the exec ends the new image at its first instruction with SIGILL, as a dry run
// under a load of busy threads showed in 12 of 30,000 starts, so a dry run that ran returns only
// once the runtime has taken a SIGCHLD sent since it began, and is errUnsignalled when none
// comes within the dry run's timeout.
func (k darwinKernel) dryRun(path string, args []string) (int, []byte, error) {
	timeout, chld := dryRunTimeout, make(chan os.Signal, 1)
	signal.Notify(chld, syscall.SIGCHLD)
	defer signal.Stop(chld)
	taken := (<-chan os.Signal)(chld)
	if testing.Testing() && k.bound > 0 {
		timeout = k.bound
	}
	if testing.Testing() && k.chld != nil {
		taken = k.chld
	}
	r, err := proc.Run(context.Background(), proc.Cmd{Path: path, Args: args, Env: []string{}, Timeout: timeout, MaxOutput: dryRunOutput, Drain: timeout}) //nolint:forbidigo // go.concurrency.1: Run takes no context, since its exec ends this program, and the dry run is bounded by its own Timeout
	if err == nil || ended(err) {
		select {
		case <-taken:
		case <-time.After(timeout):
			return -1, r.Stderr, errUnsignalled
		}
	}
	if ended(err) {
		return -1, r.Stderr, nil
	}
	return r.Code, r.Stderr, err
}

// signalled is how proc gives a child a signal ended: os/exec's exit error,
// whose ExitCode is -1. It is matched by its method, since only proc may
// import os/exec.
type signalled interface {
	error
	ExitCode() int
}

// ended is whether err is a run that ran and was ended: by its bound or its
// output cap (proc.Ended), or by a signal.
func ended(err error) bool {
	if _, ok := errors.AsType[proc.Ended](err); ok {
		return true
	}
	s, ok := errors.AsType[signalled](err)
	return ok && s.ExitCode() < 0
}
