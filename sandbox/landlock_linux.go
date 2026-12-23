//go:build linux

package sandbox

// The Landlock calls are made here, by the call numbers, constants and structs of
// golang.org/x/sys/unix, and not through go-landlock. go-landlock restricts every thread of a
// process too, by libcap's psx, whose C is built into each program that imports it where cgo is on:
// a program that imports sandbox would then need a C compiler. This block restricts one thread, the
// one it has locked and runs the exec on, so three system calls are all it needs. Don't put
// go-landlock back: tools/gate's no-c step fails on it, and so does the lint.

import (
	"errors"
	"fmt"
	"syscall" //nolint:depguard // arch.ports.23: the Landlock calls are raw system calls, which no wrapper in x/sys makes
	"unsafe"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the Landlock call numbers, constants and structs are in x/sys alone
)

// sandbox.go builds on every system, so it writes the rights and the scopes as numbers. They are the
// kernel's own: a uint holds no difference below zero, so this file builds only while each pair is
// the same.
const (
	_ = uint(-(landlockScopeAbstractUnixSocket ^ unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET))
	_ = uint(-(landlockScopeSignal ^ unix.LANDLOCK_SCOPE_SIGNAL))
	_ = uint(-(landlockAccessFSResolveUnix ^ unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX))
	_ = uint(-(landlockAccessFSRead ^ (unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR)))
	_ = uint(-(landlockAccessFSNull ^ (unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE)))
	_ = uint(-(landlockAccessFSABI6 ^ (unix.LANDLOCK_ACCESS_FS_IOCTL_DEV<<1 - 1)))
)

// landlockABI asks the kernel for the ABI it speaks, and for the errata it
// has fixed. A kernel that answers no errata, which one older than the errata
// has, has fixed none.
func (linuxKernel) landlockABI() (int, int, error) {
	abi, err := landlockAnswer(unix.LANDLOCK_CREATE_RULESET_VERSION)
	if err != nil {
		return 0, 0, err
	}
	errata, err := landlockAnswer(unix.LANDLOCK_CREATE_RULESET_ERRATA)
	if err != nil {
		errata = 0
	}
	return abi, errata, nil
}

// landlockAnswer is what landlock_create_ruleset answers the question flag
// asks. With one of those flags it makes no ruleset.
func landlockAnswer(flag uintptr) (int, error) {
	n, _, errno := syscall.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, flag)
	if errno != 0 {
		return 0, errno //nolint:wrapcheck // landlockReady wraps it, and says Landlock is not here
	}
	return int(n), nil
}

// errNoRuleset is a block that asks for a ruleset of no right and no scope.
// The kernel would refuse it too, with an errno that says less.
var errNoRuleset = errors.New("the ruleset would hold no right and no scope, so nothing would restrict the program")

// restrictHeld makes the ruleset from rules whose folders are open, each
// given to the kernel by its descriptor and never by its path, restricts this
// thread to it, and closes it.
func restrictHeld(handledFS, scoped uint64, rules []heldRule) error {
	if handledFS == 0 && scoped == 0 {
		return errNoRuleset
	}
	ruleset, err := newRuleset(handledFS, scoped, rules)
	if err != nil {
		return err
	}
	return errors.Join(restrictSelf(ruleset), syscall.Close(ruleset))
}

// newRuleset is a new ruleset that handles handledFS and scoped, with rules
// in it, for the caller to close. The kernel makes it closed at exec. When a
// rule is refused the ruleset is closed here. An older kernel takes the
// longer struct of a newer one while the fields it does not know are 0.
func newRuleset(handledFS, scoped uint64, rules []heldRule) (int, error) {
	attr := unix.LandlockRulesetAttr{Handled_access_fs: handledFS, Scoped: scoped}
	n, _, errno := syscall.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0) //nolint:gosec // G103: the call takes its struct by address, and x/sys has no wrapper
	if errno != 0 {
		return -1, fmt.Errorf("the kernel made no ruleset: %w", errno)
	}
	ruleset := int(n)
	for _, r := range rules {
		if err := addRule(ruleset, r); err != nil {
			return -1, errors.Join(err, syscall.Close(ruleset))
		}
	}
	return ruleset, nil
}

// addRule grants r's rights beneath r's open folder in ruleset.
func addRule(ruleset int, r heldRule) error {
	attr := unix.LandlockPathBeneathAttr{Allowed_access: r.allowed, Parent_fd: int32(r.fd)}                                                                 //nolint:gosec // G115: a descriptor is an int32 in the kernel
	_, _, errno := syscall.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(ruleset), unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&attr)), 0, 0, 0) //nolint:gosec // G103: the call takes its struct by address, and x/sys has no wrapper
	if errno != 0 {
		return fmt.Errorf("the kernel did not take the rule for %s: %w", r.dir, errno)
	}
	return nil
}

// restrictSelf restricts this thread, and no other, to ruleset.
func restrictSelf(ruleset int) error {
	if _, _, errno := syscall.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, uintptr(ruleset), 0, 0); errno != 0 {
		return errno //nolint:wrapcheck // applyLinux wraps it, and says the ruleset could not be set
	}
	return nil
}
