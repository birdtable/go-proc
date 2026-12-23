package sandbox

import (
	"errors"
	"os"
	"slices"
	"testing"
)

// TestTheRulesetIsTheSameNumbersOnEachABI: what each Linux block gives the kernel, on the ABIs either
// side of each branch, in the kernel's own numbers and never by the constants the code uses. Run's
// ruleset handles no file right below ABI 9 and RESOLVE_UNIX, bit 16, from it; with folders it handles
// bits 0 to 15 as well, every one granted beneath a read-write folder, bits 0, 2 and 3 beneath a
// read-only one, and bits 1 and 2 on the null device; both scope out abstract sockets and signals,
// bits 0 and 1. RunSignals scopes out signals alone. No kernel is asked, so a wrong number is red on every system.
//
// What it costs when this fails: a right or a scope has another number than the kernel's, and what
// the block says it closes is open, or the kernel refuses the ruleset and no program runs.
func TestTheRulesetIsTheSameNumbersOnEachABI(t *testing.T) {
	t.Parallel()
	open := func(k *fakeKernel) error { return linuxBlock(k, "amd64") }
	folders := func(k *fakeKernel) error {
		return linuxHolding(k, "arm64", named{readWrite: []string{"/work"}, readOnly: []string{"/lib"}})
	}
	granted := []pathRule{{"/work", 0xffff}, {"/lib", 0xd}, {"/dev/null", 0x6}}
	for _, r := range []struct {
		claim             string
		block             func(*fakeKernel) error
		abi               int
		handledFS, scoped uint64
		rules             []pathRule
	}{
		{"the files open", open, 6, 0, 0x3, nil},
		{"the files open", open, 8, 0, 0x3, nil},
		{"the files open", open, 9, 0x10000, 0x3, nil},
		{"the files open", open, 11, 0x10000, 0x3, nil},
		{"folders", folders, 6, 0xffff, 0x3, granted},
		{"folders", folders, 8, 0xffff, 0x3, granted},
		{"folders", folders, 9, 0x1ffff, 0x3, granted},
		{"folders", folders, 11, 0x1ffff, 0x3, granted},
		{"signals alone", linuxSignals, 6, 0, 0x2, nil},
		{"signals alone", linuxSignals, 9, 0, 0x2, nil},
	} {
		k := &fakeKernel{abi: r.abi, fail: "exec", failWith: errors.New("unused")}
		if err := r.block(k); !slices.Contains(k.calls, "restrict") {
			t.Errorf("%s, ABI %d: no ruleset was asked for: %v", r.claim, r.abi, err)
		}
		if k.handledFS != r.handledFS || k.scoped != r.scoped || !slices.Equal(k.rules, r.rules) {
			t.Errorf("%s, ABI %d: the ruleset handles %#x, scopes %#x and grants %+v; want %#x, %#x and %+v",
				r.claim, r.abi, k.handledFS, k.scoped, k.rules, r.handledFS, r.scoped, r.rules)
		}
	}
}

// TestLandlockLinuxUsesUnsafeOnlyInItsTwoRawCalls: the nolints for G103 in landlock_linux.go are on
// the calls that take a struct by address, so this holds its unsafe uses to those calls' arguments, as
// written today: the ruleset's struct and its size, and the rule's. unsafeUses reads any file by
// kernel_linux.go's one form, seccomp's, so what it finds here is each of these three, as a form it
// does not hold, and seccomp's as missing, and nothing else: a use anywhere else, a second one, a
// directive or cgo is one finding more.
//
// What it costs when this fails: an unsafe use grows past the two raw calls with no reviewer seeing
// it, and the kernel is given memory that is not the call's own struct.
func TestLandlockLinuxUsesUnsafeOnlyInItsTwoRawCalls(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("landlock_linux.go")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"the call on uintptr(a.seccomp), argument 3, as uintptr(unsafe.Pointer(&fprog)) is not there once",
		"the call on unix.SYS_LANDLOCK_ADD_RULE, argument 3, is uintptr(unsafe.Pointer(&attr)), which is not one of the forms rawUnsafe holds",
		"the call on unix.SYS_LANDLOCK_CREATE_RULESET, argument 1, is uintptr(unsafe.Pointer(&attr)), which is not one of the forms rawUnsafe holds",
		"the call on unix.SYS_LANDLOCK_CREATE_RULESET, argument 2, is unsafe.Sizeof(attr), which is not one of the forms rawUnsafe holds",
	}
	if got := unsafeUses(t, string(b)); !slices.Equal(got, want) {
		t.Errorf("landlock_linux.go's unsafe uses are %q, want %q", got, want)
	}
}
