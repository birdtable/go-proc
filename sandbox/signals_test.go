package sandbox

import (
	"errors"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// macSignals is the profile of the block of signals, as the docs give it.
const macSignals = `(version 1)(allow default)(deny signal)(allow signal (target same-sandbox))`

// linuxSignals runs the Linux block of signals over k, with member.
func linuxSignals(k *fakeKernel) error {
	return runLinuxSignals(k, member()[0], member(), []string{"PATH=/usr/bin"})
}

// macSignalsBlock runs the macOS block of signals over k, with member.
func macSignalsBlock(k *fakeKernel) error {
	return runMacSignals(k, member()[0], member(), []string{"PATH=/usr/bin"})
}

// TestTheLinuxBlockOfSignalsSetsTheSignalScopeAloneThenRunsTheProgram: with every step taken, on
// Landlock ABI 6 and 9, the block asks for Landlock, sets no_new_privs and a ruleset of the signal
// scope alone, no file access and no abstract socket among it, and execs the program by its
// absolute path with its arguments. It marks no descriptor, reads no stream, loads no filter and
// makes no probe. An exec that returns is the program's failure, not ErrNoBlock.
//
// What it costs when this fails: a program that needs the network, its files or a descriptor it was
// handed loses it behind a block that says it closes signals alone, or runs with the signals open.
func TestTheLinuxBlockOfSignalsSetsTheSignalScopeAloneThenRunsTheProgram(t *testing.T) {
	t.Parallel()
	for _, abi := range []int{6, 9} {
		k := &fakeKernel{abi: abi}
		err := linuxSignals(k)
		if want := []string{"landlockABI", "noNewPrivs", "restrict", "exec"}; !slices.Equal(k.calls, want) {
			t.Errorf("ABI %d: the steps were %q, want %q", abi, k.calls, want)
		}
		if k.scoped != landlockScopeSignal || k.handledFS != 0 || len(k.rules) != 0 {
			t.Errorf("ABI %d: the ruleset scopes %#x, handles %#x and grants %v; want the signal scope, %#x, alone", abi, k.scoped, k.handledFS, k.rules, landlockScopeSignal)
		}
		if want := slices.Concat([]string{member()[0]}, member()); !slices.Equal(k.ran, want) {
			t.Errorf("ABI %d: the program run was %q, want %q", abi, k.ran, want)
		}
		if err == nil || errors.Is(err, ErrNoBlock) || !strings.Contains(err.Error(), member()[0]+" could not be started behind the block of signals") {
			t.Errorf("ABI %d: an exec that returned: %v; want the program's failure, never ErrNoBlock", abi, err)
		}
	}
}

// TestALinuxKernelWithoutTheSignalScopeIsRefusedByRunSignalsAndCheckSignals: no Landlock, ABI 5,
// and ABI 6 without erratum 2 refuse the run before anything is set, and no_new_privs or a ruleset
// the kernel refuses refuses it there. Each matches ErrNoBlock and its step's error, and the
// program is never run. CheckSignals refuses the first three with the same words, and says yes at
// ABI 6 with the erratum, having asked for Landlock and nothing else: not Run's filter, its
// temporary folder or /proc/self/fd. No refusal speaks of the network or of sockets.
//
// What it costs when this fails: on an older kernel the program runs with the signals open under a
// block that says it closes them, or a caller is told no for something the block does not use.
func TestALinuxKernelWithoutTheSignalScopeIsRefusedByRunSignalsAndCheckSignals(t *testing.T) {
	t.Parallel()
	step := errors.New("the step failed")
	rows := []struct {
		claim string
		k     fakeKernel
		last  string
		says  string
		check bool // CheckSignals refuses it too
	}{
		{"no Landlock", fakeKernel{fail: "landlockABI", failWith: step}, "landlockABI", "landlock is not here, so the signals to processes outside cannot be scoped out", true},
		{"ABI 5", fakeKernel{abi: 5}, "landlockABI", "landlock speaks ABI 5, and scoping out the signals to processes outside needs 6", true},
		{"ABI 6 without erratum 2", fakeKernel{abi: 6, noErratum: true}, "landlockABI", "landlock speaks ABI 6 without erratum 2", true},
		{"no_new_privs refused", fakeKernel{abi: 6, fail: "noNewPrivs", failWith: step}, "noNewPrivs", "no_new_privs could not be set", false},
		{"the ruleset refused", fakeKernel{abi: 6, fail: "restrict", failWith: step}, "restrict", "the landlock ruleset could not be set", false},
	}
	for _, r := range rows {
		k := r.k
		err := linuxSignals(&k)
		refusedAsNoBlock(t, r.claim, err, r.k.failWith)
		if err == nil || !strings.Contains(err.Error(), r.says) || strings.Contains(err.Error(), "network") || strings.Contains(err.Error(), "socket") {
			t.Errorf("%s: %v; want it to say %q, and nothing of the network or sockets", r.claim, err, r.says)
		}
		if k.ran != nil || lastOf(k.calls) != r.last {
			t.Errorf("%s: the steps were %q and the program run %q; want %s the last, and no program", r.claim, k.calls, k.ran, r.last)
		}
		k = r.k
		checked := checkLinuxSignals(&k)
		if !slices.Equal(k.calls, []string{"landlockABI"}) {
			t.Errorf("%s: CheckSignals asked %q, want Landlock alone", r.claim, k.calls)
		}
		if !r.check {
			if checked != nil {
				t.Errorf("%s: CheckSignals: %v, want a yes: it sets nothing, so it cannot see this", r.claim, checked)
			}
			continue
		}
		refusedAsNoBlock(t, r.claim+", CheckSignals", checked, r.k.failWith)
		if checked == nil || !strings.Contains(checked.Error(), r.says) {
			t.Errorf("%s: CheckSignals: %v, want %q", r.claim, checked, r.says)
		}
	}
	if len(rows) != 5 {
		t.Fatalf("ran %d rows, want 5", len(rows))
	}
}

// TestTheMacBlockOfSignalsRunsTheSandboxWithTheSignalClausesAlone: the macOS block sets its profile
// in a dry run around /usr/bin/true, then execs the system sandbox with the same profile, the
// program and its arguments, by the start that keeps each descriptor's own mark. It marks no
// descriptor and reads no stream, before the dry run or after. The profile is the signal clauses
// alone, the same text on every call. A dry run that exits other than 0 or cannot be run, as inside
// another sandbox, refuses the run before the exec, matching ErrNoBlock.
//
// What it costs when this fails: the program loses the network or a descriptor it was handed, one
// block cannot start inside another, or a sandbox that set nothing reads as the program's own exit.
func TestTheMacBlockOfSignalsRunsTheSandboxWithTheSignalClausesAlone(t *testing.T) {
	t.Parallel()
	for range 2 {
		k := &fakeKernel{}
		err := macSignalsBlock(k)
		if want := []string{"dryRun", "execInheriting"}; !slices.Equal(k.calls, want) {
			t.Errorf("the steps were %q, want %q", k.calls, want)
		}
		if want := []string{"/usr/bin/sandbox-exec", "-p", macSignals, "/usr/bin/true"}; !slices.Equal(k.dried, want) {
			t.Errorf("the dry run was %q, want %q", k.dried, want)
		}
		want := append([]string{"/usr/bin/sandbox-exec", "/usr/bin/sandbox-exec", "-p", macSignals}, member()...)
		if !slices.Equal(k.ran, want) {
			t.Errorf("the program run was %q, want %q", k.ran, want)
		}
		refusedAsNoBlock(t, "an exec that returned", err, nil)
	}
	rows := []struct {
		claim string
		k     *fakeKernel
		says  string
	}{
		{"inside another sandbox", &fakeKernel{dryCode: 71, drySaid: []byte("sandbox-exec: sandbox_apply: Operation not permitted\n")}, `it exited 71: "sandbox-exec: sandbox_apply: Operation not permitted"`},
		{"a dry run that cannot be started", &fakeKernel{fail: "dryRun", failWith: syscall.ENOENT}, "could not be started for its dry run of the profile"},
	}
	for _, r := range rows {
		err := macSignalsBlock(r.k)
		refusedAsNoBlock(t, r.claim, err, r.k.failWith)
		if err == nil || !strings.Contains(err.Error(), r.says) || !strings.Contains(err.Error(), member()[0]+" is not run") {
			t.Errorf("%s: %v; want it to say %q and name the program", r.claim, err, r.says)
		}
		if r.k.ran != nil || lastOf(r.k.calls) != "dryRun" {
			t.Errorf("%s: the steps were %q and the program run %q; want none after the dry run", r.claim, r.k.calls, r.k.ran)
		}
	}
	if len(rows) != 2 {
		t.Fatalf("ran %d rows, want 2", len(rows))
	}
}

// TestASystemWithNoBlockOfSignalsRefusesInWordsOfItsOwn: where the system gives no block,
// RunSignals and CheckSignals refuse matching ErrNoBlock and ErrNoSystem, in words that speak of
// signals and never of the network, which stays open behind RunSignals everywhere. runNoSignals is
// their answer there, so this runs on every system.
//
// What it costs when this fails: a caller that asked for signals is told its network is the reason,
// or cannot tell a system with no block from a host that refused a step.
func TestASystemWithNoBlockOfSignalsRefusesInWordsOfItsOwn(t *testing.T) {
	t.Parallel()
	err := runNoSignals()
	const want = "this system gives no block of signals sandbox can set (Linux sets Landlock's signal scope, macOS runs /usr/bin/sandbox-exec), so the program is not run with the signals open"
	if err == nil || err.Error() != want {
		t.Errorf("a system with no block refused with %v, want %q", err, want)
	}
	refusedAsNoBlock(t, "a system with no block", err, errNoSystem)
}
