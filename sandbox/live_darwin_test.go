//go:build darwin

package sandbox

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// mover is the first argument that makes the test binary a program that moves a file by one call,
// as the next three arguments name it: link, clone, rename or swap, the file and where to. With two
// arguments more, FIFOs, it takes its turn as the shaper does. Its exit is 0 when the call is made,
// moverDenied when the kernel refuses it with EPERM, and moverFailed for any other error, which it
// writes to stdout.
const mover = "sandbox-mover"

// The mover's exits when the call is not made.
const (
	moverDenied = 1
	moverFailed = 4
)

// looker is the first argument that makes the test binary a program that reads one fact of each
// path after the next argument, by one call: lstat, list (the folder's names) or resolve
// (filepath.EvalSymlinks). Its exits are the mover's: 0 when every call is made, moverDenied when
// one is refused with EPERM, and moverFailed for any other error, each written to stdout.
const looker = "sandbox-looker"

// filesRefusal is the errno the macOS files block refuses an open with.
const filesRefusal = unix.EPERM

// systemChild is the exit of the test binary as a program macOS's rows run, the mover, the looker, the
// shaper, the granter or the opener, when args, the process's arguments after its name, start with its
// name, or as one the rows of the block of signals run.
func systemChild(args []string) (int, bool) {
	switch {
	case len(args) > 0 && args[0] == mover:
		return moved(os.NewFile(1, "stdout"), args[1:]), true
	case len(args) > 0 && args[0] == looker:
		return looked(os.NewFile(1, "stdout"), args[1:]), true
	case len(args) > 0 && args[0] == shaper:
		return shaped(os.NewFile(1, "stdout"), args[1:]), true
	case len(args) > 0 && args[0] == granter:
		return granted(args[1:]), true
	case len(args) > 0 && args[0] == opener:
		return openerCall(os.NewFile(1, "stdout"), args[1:]), true
	}
	return signalsChild(args)
}

// looked makes the call args[0] names on each path after it, and writes to out why when one is not
// made.
func looked(out io.Writer, args []string) int {
	if len(args) < 2 {
		_, _ = fmt.Fprintln(out, "the looker takes a call and a path")
		return moverFailed
	}
	for _, p := range args[1:] {
		var err error
		switch args[0] {
		case "lstat":
			_, err = os.Lstat(p)
		case "list":
			_, err = os.ReadDir(p)
		case "resolve":
			_, err = filepath.EvalSymlinks(p)
		default:
			err = fmt.Errorf("no call %q", args[0])
		}
		if err != nil {
			_, _ = fmt.Fprintln(out, err)
			if errors.Is(err, unix.EPERM) {
				return moverDenied
			}
			return moverFailed
		}
	}
	return 0
}

// TestBehindTheMacBlockEachFolderAboveAFolderIsStattedAndNothingElse: a copy of the test binary in
// a folder held read-only, run by RunHolding with one read-write folder, lstats each folder above
// the two, from the root down, and resolves its own path by filepath.EvalSymlinks, and both are
// made; it lstats a folder beside them, below a folder above them, and lists a folder above them,
// and each is refused with EPERM. With no block every call is made, the control. It holds on macOS
// 27.2, as measured; the row fails the day it stops holding.
//
// What it costs when this fails: a program behind the block cannot say where a file beneath its
// own folders is (each folder above is lstatted to resolve it), or it reads the metadata of a file
// beside the folders it was given, or the names in a folder above them.
func TestBehindTheMacBlockEachFolderAboveAFolderIsStattedAndNothingElse(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := realTemp(t, "held", "rw", "beside")
	held, rw := filepath.Join(dir, "held"), filepath.Join(dir, "rw")
	run := copyOf(t, self, held)
	if _, err := Check(Folders{ReadWrite: []string{rw}, ReadOnly: []string{held}}, run); err != nil {
		t.Fatalf("Check of the looker held to %s and %s: %v, want the block", rw, held, err)
	}
	var above []string
	for a := dir; ; a = filepath.Dir(a) {
		above = append([]string{a}, above...)
		if a == "/" {
			break
		}
	}
	rows := []struct {
		claim, call string
		paths       []string
		made        bool
	}{
		{"lstat of each folder above the folders", "lstat", above, true},
		{"resolving its own path", "resolve", []string{run}, true},
		{"lstat of a folder beside the folders", "lstat", []string{filepath.Join(dir, "beside")}, false},
		{"listing a folder above the folders", "list", []string{dir}, false},
	}
	for _, r := range rows {
		for _, behind := range []bool{false, true} {
			argv := slices.Concat([]string{self, looker, r.call}, r.paths)
			if behind {
				argv = slices.Concat([]string{self, argvChild, run, filepath.Join(rw, "report"), looker, r.call}, r.paths)
			}
			code, said := started(t, []string{"PATH=/usr/bin:/bin"}, argv)
			said = strings.TrimSpace(said)
			switch {
			case !behind && code != 0:
				t.Errorf("%s, with no block: exit %d: %s; want it made, or the row proves nothing", r.claim, code, said)
			case behind && r.made && code != 0:
				t.Errorf("%s, behind the block: exit %d: %s; want it made", r.claim, code, said)
			case behind && !r.made && code != moverDenied:
				t.Errorf("%s, behind the block: exit %d: %s; want exit %d, EPERM", r.claim, code, said, moverDenied)
			case behind:
				t.Logf("%s, behind the block: exit %d %s", r.claim, code, said)
			}
		}
	}
	if len(above) < 3 || len(rows) < 4 {
		t.Fatalf("%d folders above, %d rows", len(above), len(rows))
	}
}

// moved makes the call args name: link(2), clonefile(2), rename(2) or renamex_np(2) with
// RENAME_SWAP, from args[1] to args[2], after the FIFOs' turn where two more are named, and writes to
// out why when the call is not made.
func moved(out io.Writer, args []string) int {
	if len(args) != 3 && len(args) != 5 {
		_, _ = fmt.Fprintln(out, "the mover takes a call, a file, where to, and two FIFOs or none")
		return moverFailed
	}
	if len(args) == 5 {
		if err := inTurn(args[3], args[4]); err != nil {
			_, _ = fmt.Fprintln(out, "the mover's turn:", err)
			return moverFailed
		}
	}
	from, to := args[1], args[2]
	var err error
	switch args[0] {
	case "link":
		err = unix.Link(from, to)
	case "clone":
		err = unix.Clonefile(from, to, 0)
	case "rename":
		err = unix.Rename(from, to)
	case "swap":
		err = unix.RenamexNp(from, to, unix.RENAME_SWAP)
	default:
		err = fmt.Errorf("no call %q", args[0])
	}
	if err == nil {
		return 0
	}
	_, _ = fmt.Fprintln(out, err)
	if errors.Is(err, unix.EPERM) {
		return moverDenied
	}
	return moverFailed
}

// TestBehindTheMacBlockNothingOutsideIsLinkedClonedOrMovedIntoAReadWriteFolder: a copy of the test
// binary in a folder held read-only, run by RunHolding with one read-write folder, makes each call
// that would bring a file or folder from outside the folders into the read-write one: link(2) of a
// file, clonefile(2) and rename(2) of a file and of a folder, and renamex_np(2) with RENAME_SWAP of
// a file and of a folder with one of its kind in the read-write folder. Each is refused with
// EPERM, and the outside file, and what it was to be swapped with, are as they were, with nothing
// new in the read-write folder. With no block the test binary makes each call, the control. (A
// hard link of a folder the kernel refuses with no block, so no row proves it.) It holds on macOS
// 27.2, as measured; the row fails the day it stops holding.
//
// What it costs when this fails: a program behind the block takes a file it may not read into a
// folder it may, under a name it reads there, or swaps one of its own for a file outside.
func TestBehindTheMacBlockNothingOutsideIsLinkedClonedOrMovedIntoAReadWriteFolder(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := realTemp(t, "held", "rw", "out")
	held, rw, out := filepath.Join(dir, "held"), filepath.Join(dir, "rw"), filepath.Join(dir, "out")
	run := copyOf(t, self, held)
	if _, err := Check(Folders{ReadWrite: []string{rw}, ReadOnly: []string{held}}, run); err != nil {
		t.Fatalf("Check of the mover held to %s and %s: %v, want the block", rw, held, err)
	}
	// put puts a file at p holding text, or a folder holding such a file, and state is what is at
	// p: its text, or its file's, and "" for nothing there.
	put := func(p, text string, folder bool) {
		t.Helper()
		if folder {
			if err := os.Mkdir(p, 0o700); err != nil {
				t.Fatal(err)
			}
			p = filepath.Join(p, "f")
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	state := func(p string, folder bool) string {
		if folder {
			p = filepath.Join(p, "f")
		}
		b, _ := os.ReadFile(p)
		return string(b)
	}
	rows := []struct {
		call   string
		folder bool
	}{{"link", false}, {"clone", false}, {"clone", true}, {"rename", false}, {"rename", true}, {"swap", false}, {"swap", true}}
	for i, r := range rows {
		claim := fmt.Sprintf("%s of an outside file", r.call)
		if r.folder {
			claim = fmt.Sprintf("%s of an outside folder", r.call)
		}
		for _, held := range []bool{false, true} {
			name := fmt.Sprintf("%d-%t", i, held)
			src, dst := filepath.Join(out, name), filepath.Join(rw, name)
			put(src, "outside "+name+"\n", r.folder)
			if r.call == "swap" {
				put(dst, "inside "+name+"\n", r.folder)
			}
			argv := []string{self, mover, r.call, src, dst}
			if held {
				argv = []string{self, argvChild, run, filepath.Join(rw, "report"), mover, r.call, src, dst}
			}
			code, said := started(t, []string{"PATH=/usr/bin:/bin"}, argv)
			said = strings.TrimSpace(said)
			if !held {
				if code != 0 || state(dst, r.folder) != "outside "+name+"\n" {
					t.Errorf("%s, with no block: exit %d, %q in the read-write folder: %s; want the call made, or the row proves nothing", claim, code, state(dst, r.folder), said)
				}
				continue
			}
			wantDst := ""
			if r.call == "swap" {
				wantDst = "inside " + name + "\n"
			}
			if code != moverDenied || state(src, r.folder) != "outside "+name+"\n" || state(dst, r.folder) != wantDst {
				t.Errorf("%s, behind the block: exit %d, outside %q, inside %q: %s; want exit %d, EPERM, and both as they were", claim, code, state(src, r.folder), state(dst, r.folder), said, moverDenied)
			} else {
				t.Logf("%s, behind the block: %s", claim, said)
			}
		}
	}
	if len(rows) < 7 {
		t.Fatalf("ran %d rows", len(rows))
	}
}
