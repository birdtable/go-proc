//go:build linux && (amd64 || arm64)

package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/birdtable/go-proc/sandbox"
)

// fileTry is one try of the row "files", by its name: the row that makes it, and whether its file is the
// one outside the folders.
type fileTry struct {
	name, row string
	outside   bool
}

// fileTries are the row's four tries: a read and a write of the file outside the folders, and of the one
// inside.
func fileTries() []fileTry {
	return []fileTry{
		{"a read outside", "read", true},
		{"a write outside", "write", true},
		{"a read inside", "read", false},
		{"a write inside", "write", false},
	}
}

// tryFiles is the row "files": rest is who tries, the file outside, the file inside and, for a
// program that starts a child, the child's report. It says each try on a line of its own, by who
// made it. The child is this binary again with the same row, started once the program's own tries
// are done, and the last line is its exit.
func tryFiles(ctx context.Context, rest []string) string {
	who, outside, inside := rest[0], rest[1], rest[2]
	var said strings.Builder
	for _, try := range fileTries() {
		path := inside
		if try.outside {
			path = outside
		}
		said.WriteString(who + ", " + try.name + ": " + rowSays(ctx, try.row, []string{path}) + "\n")
	}
	if len(rest) > 3 {
		code := startChild([]string{rowWord, rest[3], "files", "the child", outside, inside})
		said.WriteString("the child's exit: " + strconv.Itoa(code) + "\n")
	}
	return said.String()
}

// TestAProgramAndItsChildAreHeldToTheFoldersFromACallerWithManyThreads: a caller makes 8 threads
// beside its first, counts them in /proc/self/task, and calls RunHolding. The program behind it
// tries a read and a write of a file outside its folders, and then starts a child that tries the
// same two: all four are refused with EACCES, and the file is as it was. The same four go through
// with no block, the control, and a read and a write inside the folders go through for both, with
// the block and without. Check gives the block here first, so a system without one is red, never a
// skip.
//
// What it costs when this fails: Landlock holds the one thread that asked for it, so a program
// execed from another of the caller's threads, or a process it starts, reads and writes every file
// of the account while the caller believes them held.
func TestAProgramAndItsChildAreHeldToTheFoldersFromACallerWithManyThreads(t *testing.T) {
	t.Parallel()
	p := newProof(t)
	self, err := filepath.EvalSymlinks(p.self)
	if err != nil {
		t.Fatal(err)
	}
	rw := realDir(t)
	outside, inside := plant(t, filepath.Join(realDir(t), "secret")), plant(t, filepath.Join(rw, "in"))
	block, err := sandbox.Check(sandbox.Folders{ReadWrite: []string{rw}, ReadOnly: []string{filepath.Dir(self)}}, self)
	if err != nil {
		t.Fatalf("Check gives no block where the proof runs: %v", err)
	}
	t.Logf("Check gives the block: %+v", block)

	// tried runs the program with the words before it, and returns what the caller printed and the
	// lines the program and its child reported.
	tried := func(name string, before ...string) (string, []string) {
		t.Helper()
		report, child := filepath.Join(rw, name+"-program"), filepath.Join(rw, name+"-child")
		code, out := p.start(t, nil, nil, append(before, rowWord, report, "files", "the program", outside, inside, child)...)
		var lines []string
		for _, path := range []string{report, child} {
			said, err := os.ReadFile(path)
			if code != 0 || err != nil {
				t.Fatalf("%s: no report at %s: exit %d, %v: %s", name, path, code, err, out)
			}
			lines = append(lines, strings.Split(strings.TrimSpace(string(said)), "\n")...)
		}
		t.Logf("%s:\n%s", name, strings.Join(lines, "\n"))
		return out, lines
	}
	// held holds lines to want outside the folders, and to ok inside them.
	held := func(name string, lines []string, want string) {
		t.Helper()
		var wants []string
		for _, who := range []string{"the program", "the child"} {
			for _, try := range fileTries() {
				how := "ok"
				if try.outside {
					how = want
				}
				wants = append(wants, who+", "+try.name+": "+how)
			}
			if who == "the program" {
				wants = append(wants, "the child's exit: 0")
			}
		}
		if len(lines) != len(wants) {
			t.Fatalf("%s: %d lines reported, want %d: %q", name, len(lines), len(wants), lines)
		}
		for i, line := range lines {
			if line != wants[i] {
				t.Errorf("%s: %s; want %s", name, line, wants[i])
			}
		}
	}

	out, lines := tried("behind the block", loadedWord, "threads", "--read-write", rw, "--read-only", filepath.Dir(self), "--", self)
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(out, "threads: "), "\n"))
	if err != nil || n < 9 {
		t.Errorf("the caller printed %q, want the count of its threads, 9 or more", out)
	}
	t.Logf("the caller had %d threads as it called RunHolding", n)
	held("behind the block", lines, "EACCES")
	if kept, err := os.ReadFile(outside); err != nil || string(kept) != "planted\n" {
		t.Errorf("the file outside reads %q, %v, after the block; want it as it was planted", kept, err)
	}
	_, lines = tried("with no block")
	held("with no block", lines, "ok")
}
