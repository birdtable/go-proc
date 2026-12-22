//go:build linux || darwin || windows

package proc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// plant writes text to the file name in dir, made with its parents if it is not there, with exactly
// the bits mode, and gives the file's path.
func plant(t *testing.T, dir, name, text string, mode os.FileMode) string {
	t.Helper()
	file := filepath.Join(dir, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, mode); err != nil {
		t.Fatal(err)
	}
	return file
}

// pathOf is a PATH value of entries as they are, empty and relative ones with them.
func pathOf(entries ...string) string {
	return strings.Join(entries, string(filepath.ListSeparator))
}

// wantHit fails t unless OnPath of name on path gives want and no error.
func wantHit(t *testing.T, what, name, path string, want PathHit) {
	t.Helper()
	if got, err := OnPath(name, path); err != nil || got != want {
		t.Errorf("%s: OnPath(%q, %q) is %+v, %v, want %+v", what, name, path, got, err, want)
	}
}

// TestOnPathGivesTheFirstProgramOnTheGivenPath: OnPath gives the program of the first folder that
// holds it, past a folder that is not there, one that is a file and one where the name is a folder's;
// and nothing, with no error, where no folder holds it or the PATH is empty.
//
// What it costs when this fails: a caller tells its user a tool is missing that a child would find, or
// names another file than the one the child starts.
func TestOnPathGivesTheFirstProgramOnTheGivenPath(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	exe := LocalFileName("tool")
	none, folder, first, second := filepath.Join(tmp, "none"), filepath.Join(tmp, "folder"), filepath.Join(tmp, "a b"), filepath.Join(tmp, "second")
	if err := os.MkdirAll(filepath.Join(folder, exe), 0o700); err != nil {
		t.Fatal(err)
	}
	file := plant(t, tmp, "file", "", 0o600)
	one := plant(t, first, exe, "#!/bin/sh\n", 0o700)
	two := plant(t, second, exe, "#!/bin/sh\n", 0o700)

	wantHit(t, "the program in both folders", "tool", pathOf(first, second), PathHit{Program: one})
	wantHit(t, "the folders the other way round", "tool", pathOf(second, first), PathHit{Program: two})
	wantHit(t, "after a missing folder, a file and a folder of the name", "tool", pathOf(none, file, folder, second), PathHit{Program: two})
	wantHit(t, "a folder of the name alone", "tool", folder, PathHit{})
	wantHit(t, "another name", "other", pathOf(first, second), PathHit{})
	wantHit(t, "an empty PATH", "tool", "", PathHit{})
}

// TestOnPathSkipsEmptyAndRelativeEntries: an empty entry, . and a relative one, and on Windows one
// with no drive and one with a drive and no root, each reaching a folder that holds the program from
// this process's current folder, give nothing; an absolute entry after them is still found.
//
// What it costs when this fails: a caller's own current folder answers for a child that runs in
// another, and a file left there passes for the tool.
func TestOnPathSkipsEmptyAndRelativeEntries(t *testing.T) {
	// serial: changes this process's current folder
	here, exe := t.TempDir(), LocalFileName("tool")
	plant(t, here, exe, "#!/bin/sh\n", 0o700)
	plant(t, filepath.Join(here, "sub"), exe, "#!/bin/sh\n", 0o700)
	want := plant(t, filepath.Join(here, "abs"), exe, "#!/bin/sh\n", 0o700)
	t.Chdir(here)
	entries := []string{"", ".", "sub", "." + string(filepath.Separator) + "sub"}
	if drive := filepath.VolumeName(here); drive != "" {
		entries = append(entries, strings.TrimPrefix(here, drive), drive+"sub")
	}
	for _, entry := range entries {
		wantHit(t, "the entry alone, among empty ones", "tool", pathOf("", entry, ""), PathHit{})
	}
	wantHit(t, "an absolute entry after them", "tool", pathOf(append(entries, filepath.Dir(want))...), PathHit{Program: want})
}

// TestOnPathReadsNoPathOfThisProcess: a program in a folder of this process's own PATH, which
// exec.LookPath would find, is not found on another PATH that lacks the folder, nor on an empty one.
//
// What it costs when this fails: a tool the caller has and the child lacks is called there.
func TestOnPathReadsNoPathOfThisProcess(t *testing.T) {
	// serial: sets this process's PATH
	own, given := t.TempDir(), t.TempDir()
	want := plant(t, own, LocalFileName("tool"), "#!/bin/sh\n", 0o700)
	t.Setenv("PATH", own)
	wantHit(t, "a PATH without the folder", "tool", given, PathHit{})
	wantHit(t, "an empty PATH", "tool", "", PathHit{})
	wantHit(t, "a PATH with the folder", "tool", pathOf(given, own), PathHit{Program: want})
}

// TestOnPathRefusesANameThatIsNoFileName: an empty name, . and .., and a name holding a NUL or a
// separator of this system, are refused by ErrProgramName with nothing found, one that would reach a
// program from the folder among them; \ and : are a name's own on Linux and macOS.
//
// What it costs when this fails: a name such as ../tool is answered from a folder that is not on the
// PATH.
func TestOnPathRefusesANameThatIsNoFileName(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	plant(t, dir, LocalFileName("tool"), "#!/bin/sh\n", 0o700)
	plant(t, sub, LocalFileName("tool"), "#!/bin/sh\n", 0o700)
	names := []string{"", ".", "..", "../tool", "/tool", "sub/tool", "tool/", "tool\x00"}
	if hostGOOS() == "windows" {
		names = append(names, `..\tool`, `sub\tool`, `tool\`, "C:tool", "tool:stream")
	} else {
		want := plant(t, dir, `a\b:c`, "#!/bin/sh\n", 0o700)
		wantHit(t, `a name holding \ and :`, `a\b:c`, dir, PathHit{Program: want})
	}
	for _, name := range names {
		if got, err := OnPath(name, pathOf(sub, dir)); !errors.Is(err, ErrProgramName) || got != (PathHit{}) {
			t.Errorf("OnPath(%q) is %+v, %v, want nothing and ErrProgramName", name, got, err)
		}
	}
}

// TestANilStoredInErrProgramNameRefusesStill: with nil stored in ErrProgramName, OnPath still refuses
// a name that holds a separator, by the value ErrProgramName was built with.
//
// What it costs when this fails: `proc.ErrProgramName = nil` anywhere in the binary changes what a
// refusal wraps.
func TestANilStoredInErrProgramNameRefusesStill(t *testing.T) { //nolint:paralleltest // serial: stores nil in ErrProgramName, which the package's other tests read
	built := storeNil(t, &ErrProgramName)
	if got, err := OnPath("a/b", t.TempDir()); !errors.Is(err, built) || got != (PathHit{}) {
		t.Errorf("OnPath of a name holding / with nil in ErrProgramName: %+v, %v, want nothing and ErrProgramName as built", got, err)
	}
}
