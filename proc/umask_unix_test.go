//go:build linux || darwin

package proc

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// umaskSaid is what the helper of mode wrote to stdout; a run that fails or exits with a code other
// than 0 fails the test.
func umaskSaid(t *testing.T, mode string, args ...string) string {
	t.Helper()
	res, err := Run(t.Context(), helperCmd(t, mode, args...))
	if err != nil || res.Code != 0 {
		t.Fatalf("%s %q: %v, Code %d, stderr %q", mode, args, err, res.Code, res.Stderr)
	}
	return string(res.Stdout)
}

// TestNarrowUmaskTakesTheWriteRightOfGroupAndOthers: after NarrowUmask a process whose mask was 0 or
// 0002 has 0022, and a file and a folder it then makes asking for every right are 0755.
//
// What it costs when this fails: another user of the machine writes the files of a process that asked
// that none can, and what its user then runs or reads is theirs.
func TestNarrowUmaskTakesTheWriteRightOfGroupAndOthers(t *testing.T) {
	t.Parallel()
	const want = "file 0755\nfolder 0755\nmask 0022\n"
	for _, from := range []string{"0000", "0002"} {
		if got := umaskSaid(t, "umask-narrow", from, t.TempDir()); got != want {
			t.Errorf("from %s: %q, want %q", from, got, want)
		}
	}
}

// TestNarrowUmaskKeepsWhatAStricterMaskTakes: a mask of 0077 stays 0077 and one of 0022 stays 0022,
// and one of 0007 becomes 0027, which takes all the old one took; a file and a folder made after it
// have the rights that mask leaves.
//
// What it costs when this fails: a process whose user keeps their files to themselves makes ones
// every other user can read, by the call that was to narrow them.
func TestNarrowUmaskKeepsWhatAStricterMaskTakes(t *testing.T) {
	t.Parallel()
	for _, row := range []struct{ from, rights, mask string }{
		{"0077", "0700", "0077"},
		{"0022", "0755", "0022"},
		{"0007", "0750", "0027"},
	} {
		want := fmt.Sprintf("file %s\nfolder %s\nmask %s\n", row.rights, row.rights, row.mask)
		if got := umaskSaid(t, "umask-narrow", row.from, t.TempDir()); got != want {
			t.Errorf("from %s: %q, want %q", row.from, got, want)
		}
	}
}

// TestAChildStartedAfterNarrowUmaskInheritsTheMask: a program that Run or Start starts from a process
// whose mask was 0, once it has called NarrowUmask, has 0022.
//
// What it costs when this fails: the folders a caller's git makes can be written by every user, as if
// the caller had not asked.
func TestAChildStartedAfterNarrowUmaskInheritsTheMask(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"run", "start"} {
		if got, want := umaskSaid(t, "umask-child", "0000", how), "mask 0022\n"; got != want {
			t.Errorf("a child by %s: %q, want %q", how, got, want)
		}
	}
}

// TestNarrowUmaskCalledFromManyGoroutinesLeavesNoMaskOf0777: with four goroutines that call
// NarrowUmask over and over, each of sixteen children started meanwhile has 0022, and so has the
// process once they stop.
//
// What it costs when this fails: a second call, or a child started during one, keeps the 0777 that
// stands for a moment, and every file it makes from then on can't be read by its own user.
func TestNarrowUmaskCalledFromManyGoroutinesLeavesNoMaskOf0777(t *testing.T) {
	t.Parallel()
	want := strings.Repeat("mask 0022\n", umaskChildren+1)
	if got := umaskSaid(t, "umask-callers", "0000"); got != want {
		t.Errorf("the children's masks, then the process's own: %q, want %q", got, want)
	}
}

// TestAFileMadeWhileNarrowUmaskRunsHasNoRightTheOldMaskTook: of the files a process whose mask is
// 0077 makes while another goroutine calls NarrowUmask over and over, none has a right for group or
// others.
//
// What it costs when this fails: NarrowUmask widens a stricter mask for a moment, and a secret its
// caller writes in that moment can be read by every user.
func TestAFileMadeWhileNarrowUmaskRunsHasNoRightTheOldMaskTook(t *testing.T) {
	t.Parallel()
	said := umaskSaid(t, "umask-files", "0077", t.TempDir())
	rights, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(said, "rights "), "\n"), 8, 32)
	if err != nil {
		t.Fatal(err)
	}
	if rights&^0o600 != 0 {
		t.Errorf("the rights any of the files was given: %04o, want none beyond 0600", rights)
	}
}

// TestNarrowUmaskByOnlyAddsTheMaskItIsGiven: 077 on a mask of 0022 gives 0077, 022 on one of 0077 leaves
// it, and on one of 0007 gives 0027. A mask of 0, and one with a bit outside 0777, a set-user-id bit as
// package fs writes it among them, is refused and leaves the mask as it was.
//
// What it costs when this fails: a program that asked for files only its user can read makes ones others
// can, or a call that was to take a right gives one back.
func TestNarrowUmaskByOnlyAddsTheMaskItIsGiven(t *testing.T) {
	t.Parallel()
	for _, row := range []struct{ from, by, want string }{
		{"0022", "0077", "mask 0077\n"},
		{"0077", "0022", "mask 0077\n"},
		{"0007", "0022", "mask 0027\n"},
		{"0022", "0", "refused\nmask 0022\n"},
		{"0022", "01000", "refused\nmask 0022\n"},
		{"0022", "01077", "refused\nmask 0022\n"},
		{"0022", "040000077", "refused\nmask 0022\n"},
	} {
		if got := umaskSaid(t, "umask-by", row.from, row.by); got != row.want {
			t.Errorf("%s on a mask of %s: %q, want %q", row.by, row.from, got, row.want)
		}
	}
}
