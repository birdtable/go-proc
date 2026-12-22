package sandbox

import (
	"errors"
	"os"
	"runtime"
	"slices"
	"testing"
)

// TestProgramsAreEveryProgramTheMacBlockStartsAndNoOther: the programs the macOS block starts, on a
// fake kernel, with and without folders, are Programs' list on macOS, each started by its path and
// none missing from the list or left on it unstarted: the path Check stats, the path the dry run
// starts and the program the sandbox runs in it, and the path the exec starts. The block of signals
// starts none that is not listed. Off macOS the list is
// nil, on Linux, Windows and FreeBSD alike.
//
// What it costs when this fails: a caller that walks Programs' list before a run walks a path the
// block does not start, and the block starts a program, by a name another account may change, that
// no walk saw.
func TestProgramsAreEveryProgramTheMacBlockStartsAndNoOther(t *testing.T) {
	t.Parallel()
	want := programsOn("darwin")
	if len(want) == 0 {
		t.Fatal("Programs is empty on macOS")
	}
	for _, n := range []named{{}, {readWrite: []string{"/w"}, readOnly: []string{"/r"}}} {
		k := &fakeKernel{fail: "exec", failWith: errors.New("unused")}
		_ = macHolding(k, n)
		var statted []string
		_ = checkMac(func(p string) (os.FileInfo, error) {
			statted = append(statted, p)
			return nil, os.ErrNotExist
		})
		if len(k.dried) == 0 || len(k.ran) == 0 || len(statted) == 0 {
			t.Fatalf("with %v: dry run %q, exec %q, stat %q; want each made", n, k.dried, k.ran, statted)
		}
		started := []string{statted[0], k.dried[0], k.dried[len(k.dried)-1], k.ran[0]}
		for _, p := range started {
			if !slices.Contains(want, p) {
				t.Errorf("with %v: the block starts %q, which Programs %q does not list", n, p, want)
			}
		}
		for _, p := range want {
			if !slices.Contains(started, p) {
				t.Errorf("with %v: Programs lists %q, which the block never starts (%q)", n, p, started)
			}
		}
	}
	k := &fakeKernel{fail: "execInheriting", failWith: errors.New("unused")}
	_ = macSignalsBlock(k)
	if len(k.dried) == 0 || len(k.ran) == 0 {
		t.Fatalf("the block of signals: dry run %q, exec %q; want each made", k.dried, k.ran)
	}
	for _, p := range []string{k.dried[0], k.dried[len(k.dried)-1], k.ran[0]} {
		if !slices.Contains(want, p) {
			t.Errorf("the block of signals starts %q, which Programs %q does not list", p, want)
		}
	}
	for _, goos := range []string{"linux", "windows", "freebsd"} {
		if got := programsOn(goos); got != nil {
			t.Errorf("Programs on %s is %q, want nil", goos, got)
		}
	}
}

// TestProgramsOnThisSystemAreFilesThatRun: on macOS Programs is /usr/bin/sandbox-exec and then
// /usr/bin/true, each an absolute path to a regular file with an execute bit, and a caller's change
// to the slice does not reach the next call; on every other system it is nil.
//
// What it costs when this fails: a caller walks a path that is not the program the block starts, or
// changes the list the next caller reads.
func TestProgramsOnThisSystemAreFilesThatRun(t *testing.T) {
	t.Parallel()
	got := Programs()
	if runtime.GOOS != "darwin" { //nolint:forbidigo // arch.ports.1: the files Programs names are only there to stat on macOS
		if got != nil {
			t.Errorf("Programs on %s is %q, want nil", runtime.GOOS, got) //nolint:forbidigo // arch.ports.1: names the system in the failure
		}
		return
	}
	if want := []string{"/usr/bin/sandbox-exec", "/usr/bin/true"}; !slices.Equal(got, want) {
		t.Fatalf("Programs is %q, want %q", got, want)
	}
	for _, p := range got {
		st, err := os.Lstat(p)
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
			t.Errorf("%s: %v, %v; want a regular file with an execute bit", p, st, err)
		}
	}
	got[0] = "/tmp/changed"
	if again := Programs(); again[0] != "/usr/bin/sandbox-exec" {
		t.Errorf("a caller's change reached the next call: %q", again)
	}
}
