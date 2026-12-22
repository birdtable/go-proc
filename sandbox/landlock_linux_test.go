//go:build linux

package sandbox

import (
	"errors"
	"math"
	"runtime"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// onItsOwnThread runs f on a thread of its own, locked and never unlocked, so
// what f does to its thread ends with it.
func onItsOwnThread(f func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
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
// closed. The thread takes a descriptor table of its own with nothing above stderr in it, so no other
// test's descriptor is in the way: the first ruleset, the control, is descriptor 3, and after a refused
// rule 3 is open to nothing.
//
// What it costs when this fails: each run that is refused leaves a descriptor open in the caller, which
// a caller that tries again and again runs out of.
func TestARuleRefusedLeavesNoRulesetOpen(t *testing.T) {
	t.Parallel()
	err := onItsOwnThread(func() error {
		if err := unix.CloseRange(3, math.MaxUint32, unix.CLOSE_RANGE_UNSHARE); err != nil {
			return err
		}
		fd, err := newRuleset(landlockAccessFSABI6, 0, nil)
		if err != nil {
			return err
		}
		if err := syscall.Close(fd); err != nil {
			return err
		}
		if fd != 3 {
			t.Errorf("the control, a ruleset made: descriptor %d, want 3", fd)
		}
		if _, err := newRuleset(landlockAccessFSABI6, 0, []heldRule{{pathRule{"/none", landlockAccessFSRead}, -1}}); err == nil {
			t.Error("a rule for no open folder was taken")
		}
		if _, err := unix.FcntlInt(3, unix.F_GETFD, 0); !errors.Is(err, syscall.EBADF) {
			t.Errorf("descriptor 3 after a refused rule: %v, want EBADF, nothing open there", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
