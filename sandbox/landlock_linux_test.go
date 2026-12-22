//go:build linux

package sandbox

import (
	"errors"
	"runtime"
	"syscall" //nolint:depguard // arch.ports.23: the rows want the kernel's own errnos, and close a ruleset by its descriptor
	"testing"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: a row takes its own descriptor table by unshare and asks for a descriptor by fcntl, in x/sys alone
)

// onItsOwnThread runs f on a thread of its own, locked and never unlocked, so
// what f does to its thread ends with it. That thread is never the process's
// main one, which the Go runtime parks for good where it would end another: a
// descriptor table f made its own would live on there, with a copy of every
// descriptor other tests had open.
func onItsOwnThread(f func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		if unix.Gettid() == unix.Getpid() {
			defer runtime.UnlockOSThread()
			done <- onItsOwnThread(f) // on another thread, as this one is held until it answers
			return
		}
		done <- f()
	}()
	return <-done
}

// TestEachLandlockCallGivesTheKernelsOwnRefusal: a ruleset of a right no kernel has is refused with
// EINVAL, a rule for a ruleset or a folder that is no open descriptor with EBADF, and a thread
// restricted to one that is not with EBADF, with no_new_privs set first, as the block sets it: without
// it the kernel refuses with EPERM before it looks at the descriptor.
//
// What it costs when this fails: a Landlock call the kernel refused is taken as made, and the program
// runs with nothing restricting it, or the refusal does not say why.
func TestEachLandlockCallGivesTheKernelsOwnRefusal(t *testing.T) {
	t.Parallel()
	if _, err := newRuleset(1<<63, 0, nil); !errors.Is(err, syscall.EINVAL) {
		t.Errorf("a ruleset of a right no kernel has: %v, want EINVAL", err)
	}
	none := heldRule{pathRule{"/none", landlockAccessFSRead}, -1}
	if err := addRule(-1, none); !errors.Is(err, syscall.EBADF) {
		t.Errorf("a rule for no ruleset: %v, want EBADF", err)
	}
	if _, err := newRuleset(landlockAccessFSABI6, 0, []heldRule{none}); !errors.Is(err, syscall.EBADF) {
		t.Errorf("a rule for no open folder: %v, want EBADF", err)
	}
	err := onItsOwnThread(func() error {
		if err := (linuxKernel{}).noNewPrivs(); err != nil {
			return err
		}
		return restrictSelf(-1)
	})
	if !errors.Is(err, syscall.EBADF) {
		t.Errorf("a thread restricted to no ruleset: %v, want EBADF", err)
	}
}

// TestARuleRefusedLeavesNoRulesetOpen: when the kernel refuses a rule, the ruleset made for it is
// closed. The thread takes a copy of the descriptor table for its own, so no other test opens or closes
// one in it, and nothing in it is closed, as the Go runtime polls through it: the first ruleset, the
// control, is made and closed, a ruleset made next takes the same number, the lowest free, and after a
// refused rule that number is open to nothing.
//
// What it costs when this fails: each run that is refused leaves a descriptor open in the caller, which
// a caller that tries again and again runs out of.
func TestARuleRefusedLeavesNoRulesetOpen(t *testing.T) {
	t.Parallel()
	err := onItsOwnThread(func() error {
		if err := unix.Unshare(unix.CLONE_FILES); err != nil {
			return err //nolint:wrapcheck // the row fails with it
		}
		fd, err := newRuleset(landlockAccessFSABI6, 0, nil)
		if err != nil {
			return err
		}
		if err := syscall.Close(fd); err != nil {
			return err //nolint:wrapcheck // the row fails with it
		}
		if _, err := newRuleset(landlockAccessFSABI6, 0, []heldRule{{pathRule{"/none", landlockAccessFSRead}, -1}}); err == nil {
			t.Error("a rule for no open folder was taken")
		}
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); !errors.Is(err, syscall.EBADF) {
			t.Errorf("descriptor %d after a refused rule: %v, want EBADF, nothing open there", fd, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
