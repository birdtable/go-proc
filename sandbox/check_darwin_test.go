//go:build darwin

package sandbox

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckOnThisMacSaysWhichBlockItGives: on macOS, where sandbox-exec is there as the tests need,
// Check with good folders and with none is nil with macOS's Block: the network, daemons by
// mach-lookup, the terminal and a signal to a process outside closed, and launchd open. Good
// folders hold the program, named by its real file; folders that leave its folder out are ErrUsage.
//
// What it costs when this fails: a caller asks first on macOS and is told launchd is closed, which
// the profile leaves open.
func TestCheckOnThisMacSaysWhichBlockItGives(t *testing.T) {
	t.Parallel()
	dir := realTemp(t, "rw", "ro")
	self, err := os.Executable()
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Check(Folders{ReadWrite: []string{dir + "/rw"}, ReadOnly: []string{dir + "/ro"}}, self); !errors.Is(err, ErrUsage) {
		t.Errorf("Check with folders that leave the program's out: %v, want ErrUsage", err)
	}
	for claim, f := range map[string]Folders{
		"good folders": {ReadWrite: []string{dir + "/rw"}, ReadOnly: []string{dir + "/ro", filepath.Dir(self)}},
		"no folders":   {},
	} {
		if b, err := Check(f, self); err != nil || b != macGives() {
			t.Errorf("Check with %s: Block %+v, %v, want macOS's, %+v", claim, b, err, macGives())
		}
	}
}

// TestCheckOnThisMacAsksTheNamesOfTheReadWriteFolders: with two read-write folders, one of which this
// account may not read, Check is ErrNoBlock naming that folder, as RunHolding would be; with both
// readable, and with that folder alone, the program in it, it is nil.
//
// What it costs when this fails: a caller asks first and is told yes, and its run is refused.
func TestCheckOnThisMacAsksTheNamesOfTheReadWriteFolders(t *testing.T) {
	t.Parallel()
	dir := realTemp(t, "rw", "closed")
	rw, closed := filepath.Join(dir, "rw"), filepath.Join(dir, "closed")
	self, err := os.Executable()
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		t.Fatal(err)
	}
	held := []string{filepath.Dir(self)}
	if _, err := Check(Folders{ReadWrite: []string{rw, closed}, ReadOnly: held}, self); err != nil {
		t.Errorf("Check with two read-write folders that can be read: %v, want nil", err)
	}
	inside := copyOf(t, self, closed)
	if err := os.Chmod(closed, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	if b, err := Check(Folders{ReadWrite: []string{rw, closed}, ReadOnly: held}, self); !errors.Is(err, ErrNoBlock) || errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), closed) || b != (Block{}) {
		t.Errorf("Check with a read-write folder that cannot be read: Block %+v, %v; want ErrNoBlock naming %s", b, err, closed)
	}
	if _, err := Check(Folders{ReadWrite: []string{closed}}, inside); err != nil {
		t.Errorf("Check with that folder alone, the program in it: %v, want nil, as no name is asked", err)
	}
}

// TestCheckOnThisMacRefusesAReadOnlyFolderBeneathAReadWriteOneHoweverItsLettersAreWritten: a read-only
// folder beneath a read-write one is ErrUsage from Check naming it, with the read-write folder's name
// in other letters on the way to it, and with a name that holds an accent written as one character by
// one and as a letter and its accent by the other. Each folder alone, with the program's, is nil, the
// control. A row is left out, and said so, on a volume that tells the two spellings apart.
//
// What it costs when this fails: a folder the caller named read-only is written.
func TestCheckOnThisMacRefusesAReadOnlyFolderBeneathAReadWriteOneHoweverItsLettersAreWritten(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		t.Fatal(err)
	}
	held := filepath.Dir(self)
	for _, r := range []struct{ claim, made, other string }{
		{"in other letters", "work", "WORK"},
		{"with a composed and a decomposed accent", "caf\u00e9", "cafe\u0301"},
	} {
		dir := realTemp(t, r.made+"/ro")
		rw, ro := filepath.Join(dir, r.made), filepath.Join(dir, r.other, "ro")
		if _, err := os.Stat(ro); errors.Is(err, fs.ErrNotExist) {
			t.Logf("%s: left out, as this volume tells the two apart", r.claim)
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		for _, f := range []Folders{{ReadWrite: []string{rw}, ReadOnly: []string{held}}, {ReadOnly: []string{ro, held}}} {
			if _, err := Check(f, self); err != nil {
				t.Errorf("%s: Check with %+v: %v, want nil", r.claim, f, err)
			}
		}
		if b, err := Check(Folders{ReadWrite: []string{rw}, ReadOnly: []string{held, ro}}, self); !errors.Is(err, ErrUsage) || errors.Is(err, ErrNoBlock) || !strings.Contains(err.Error(), ro) || b != (Block{}) {
			t.Errorf("%s: Check with %s read-write and %s read-only: Block %+v, %v; want ErrUsage naming the read-only one", r.claim, rw, ro, b, err)
		}
	}
}
