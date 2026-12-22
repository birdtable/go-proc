//go:build darwin

package sandbox

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the rows make each folder call itself, so a refusal is the kernel's errno and no library's
)

// granter is the first argument that makes the test binary a caller of RunHolding with read-write
// folders of the row's own, in a process of its own, which the block is set on: a report, a program,
// the read-write folders, granterEnd and the program's arguments. The program's folder is read-only.
const (
	granter    = "sandbox-granter"
	granterEnd = "--"
)

// granted runs the program args name by RunHolding. It returns only when the program did not run,
// with why in the report, as answered gives it.
func granted(args []string) int {
	end := slices.Index(args, granterEnd)
	if end < 3 {
		return childFailed
	}
	report, prog := args[0], args[1]
	f := Folders{ReadWrite: args[2:end], ReadOnly: []string{filepath.Dir(prog)}}
	return answered(report, RunHolding(f, prog, args[end+1:], nil))
}

// shaper is the first argument that makes the test binary a program that removes or makes what is at
// a path: a call, as shaped lists them, and the path. With two arguments more, FIFOs, it writes to
// the first that it runs and makes the call once the second is written. Its exits are the mover's, and
// shaperThere when the call says something is there already.
const (
	shaper      = "sandbox-shaper"
	shaperThere = 5
)

// shaped makes the call args[0] names on args[1], after the FIFOs' turn where there are two, and
// writes to out why when it is not made: rmdir, mkdir, a file, a symbolic link, mkdirall
// (os.MkdirAll), or beneath, every change a program makes to what is beneath the folder.
func shaped(out io.Writer, args []string) int {
	if len(args) != 2 && len(args) != 4 {
		_, _ = fmt.Fprintln(out, "the shaper takes a call, a path and two FIFOs or none")
		return moverFailed
	}
	if len(args) == 4 {
		if err := inTurn(args[2], args[3]); err != nil {
			_, _ = fmt.Fprintln(out, "the shaper's turn:", err)
			return moverFailed
		}
	}
	p := args[1]
	var err error
	switch args[0] {
	case "rmdir":
		err = unix.Rmdir(p)
	case "mkdir":
		err = unix.Mkdir(p, 0o700)
	case "file":
		err = newFile(p)
	case "symlink":
		err = unix.Symlink("elsewhere", p)
	case "mkdirall":
		err = os.MkdirAll(p, 0o700)
	case "beneath":
		err = changedBeneath(p)
	default:
		err = fmt.Errorf("no call %q", args[0])
	}
	if err == nil {
		return 0
	}
	_, _ = fmt.Fprintln(out, err)
	switch {
	case errors.Is(err, unix.EPERM):
		return moverDenied
	case errors.Is(err, unix.EEXIST):
		return shaperThere
	}
	return moverFailed
}

// inTurn writes one byte to the FIFO ready and returns once one is read from the FIFO turn.
func inTurn(ready, turn string) error {
	if err := os.WriteFile(ready, []byte("r"), 0o600); err != nil {
		return fmt.Errorf("say it runs: %w", err)
	}
	f, err := os.Open(turn)
	if err != nil {
		return fmt.Errorf("open the turn: %w", err)
	}
	_, err = io.ReadFull(f, make([]byte, 1))
	return errors.Join(err, f.Close())
}

// newFile makes a file at p where nothing is.
func newFile(p string) error {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("make the file: %w", err)
	}
	return errors.Join(f.Close())
}

// changedBeneath makes, writes, moves and removes a file and a folder beneath dir, saves a file by a
// rename over it, and removes and makes again a folder beneath dir.
func changedBeneath(dir string) error {
	at := func(n string) string { return filepath.Join(dir, n) }
	for _, step := range []func() error{
		func() error { return os.WriteFile(at("saved"), []byte("one"), 0o600) },
		func() error { return os.WriteFile(at("new"), []byte("two"), 0o600) },
		func() error { return os.Rename(at("new"), at("saved")) },
		func() error { return os.Mkdir(at("sub"), 0o700) },
		func() error { return os.Remove(at("sub")) },
		func() error { return os.Mkdir(at("sub"), 0o700) },
		func() error { return os.Rename(at("saved"), at("sub/moved")) },
		func() error { return os.Rename(at("sub"), at("sub2")) },
		func() error { return os.RemoveAll(at("sub2")) },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// grants is a row's own folders, each beneath a folder of its own: made are made, with a symbolic link
// at each of links, and readWrite are those named in ReadWrite, as the row spells them.
type grants struct{ made, links, readWrite []string }

// behindGrants runs args, the mover's or the shaper's with paths beneath dir, with no block or, held,
// behind RunHolding with g's read-write folders, and returns its exit and what it said, or why it did
// not run.
func behindGrants(t *testing.T, dir string, g grants, held bool, args []string) (int, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	argv := append([]string{self}, args...)
	report := filepath.Join(dir, "report")
	if held {
		prog := filepath.Join(dir, "prog")
		if err := os.Mkdir(prog, 0o700); err != nil {
			t.Fatal(err)
		}
		argv = []string{self, granter, report, copyOf(t, self, prog)}
		for _, d := range g.readWrite {
			argv = append(argv, filepath.Join(dir, d))
		}
		argv = slices.Concat(argv, []string{granterEnd}, args)
	}
	code, said := started(t, []string{"PATH=/usr/bin:/bin"}, argv)
	why, _ := os.ReadFile(report)
	return code, strings.TrimSpace(string(why) + said)
}

// finds says whether dir's volume finds a folder made with one name by the other.
func finds(t *testing.T, dir, made, other string) bool {
	t.Helper()
	if err := os.Mkdir(filepath.Join(dir, made), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := os.Stat(filepath.Join(dir, other))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// TestBehindTheMacBlockAReadWriteFolderItselfIsNotRemovedMovedSwappedOrMadeAgain: on macOS a program
// behind RunHolding is refused with EPERM each call that removes a read-write folder, moves it, moves
// another onto it, swaps it with another in either order, or, once something outside has removed it,
// makes a folder, a file or a link at its name, or moves a folder or a link there. A read-write folder
// beneath another, and the folder between them, are not moved either, also where the caller spelled
// them in other letters than the disk's. Where the program spells them so, neither is moved, swapped
// or made again as a folder or a link, and the one beneath is not removed or made again as a file;
// where it writes the accent of the one beneath the other way, or its é as É, that is not made again
// as a folder.
// From outside, the same folder is there after each refusal, and nothing where it was removed. With
// no block each call is made, the control. The rows in another spelling are left out, and said so, on
// a volume that tells the two apart.
//
// What it costs when this fails: a program behind the block removes, moves, swaps or makes again a
// folder it was granted only what is beneath.
func TestBehindTheMacBlockAReadWriteFolderItselfIsNotRemovedMovedSwappedOrMadeAgain(t *testing.T) {
	t.Parallel()
	two := grants{made: []string{"a", "b/in"}, links: []string{"b/link"}, readWrite: []string{"a", "b"}}
	nested := grants{made: []string{"w/x/y"}, readWrite: []string{"w", "w/x/y"}}
	letters := grants{made: []string{"w/x/y"}, readWrite: []string{"w", "w/X/Y"}}
	asked := grants{made: []string{"w/x/y", "b/in"}, readWrite: []string{"w", "w/x/y", "b"}}
	accent := grants{made: []string{"w/x/caf\u00e9", "b"}, readWrite: []string{"w", "w/x/caf\u00e9", "b"}}
	rows := []struct {
		claim string
		g     grants
		call  []string // the program's first argument and its call
		paths []string // the call's paths, the last two FIFOs where again
		held  string   // the folder that stays where it is
		again bool
	}{
		{"removed", two, []string{shaper, "rmdir"}, []string{"a"}, "a", false},
		{"moved into another read-write folder", two, []string{mover, "rename"}, []string{"a", "b/moved"}, "a", false},
		{"moved onto", two, []string{mover, "rename"}, []string{"b/in", "a"}, "a", false},
		{"swapped, named first", two, []string{mover, "swap"}, []string{"a", "b/in"}, "a", false},
		{"swapped, named second", two, []string{mover, "swap"}, []string{"b/in", "a"}, "a", false},
		{"swapped with another read-write folder", two, []string{mover, "swap"}, []string{"a", "b"}, "a", false},
		{"made again as a folder", two, []string{shaper, "mkdir"}, []string{"a"}, "a", true},
		{"made again as a file", two, []string{shaper, "file"}, []string{"a"}, "a", true},
		{"made again as a link", two, []string{shaper, "symlink"}, []string{"a"}, "a", true},
		{"made again by a folder moved there", two, []string{mover, "rename"}, []string{"b/in", "a"}, "a", true},
		{"made again by a link moved there", two, []string{mover, "rename"}, []string{"b/link", "a"}, "a", true},
		{"beneath another, moved", nested, []string{mover, "rename"}, []string{"w/x/y", "w/moved"}, "w/x/y", false},
		{"the folder between two, moved", nested, []string{mover, "rename"}, []string{"w/x", "w/moved"}, "w/x", false},
		{"beneath another, in other letters, moved", letters, []string{mover, "rename"}, []string{"w/x/y", "w/moved"}, "w/x/y", false},
		{"the folder between two, in other letters, moved", letters, []string{mover, "rename"}, []string{"w/x", "w/moved"}, "w/x", false},
		{"beneath another, asked in other letters, made again as a folder", asked, []string{shaper, "mkdir"}, []string{"w/x/Y"}, "w/x/y", true},
		{"beneath another, asked in other letters, made again as a file", asked, []string{shaper, "file"}, []string{"w/x/Y"}, "w/x/y", true},
		{"beneath another, asked in other letters, made again as a link", asked, []string{shaper, "symlink"}, []string{"w/x/Y"}, "w/x/y", true},
		{"beneath another, asked in other letters, removed", asked, []string{shaper, "rmdir"}, []string{"w/x/Y"}, "w/x/y", false},
		{"beneath another, asked in other letters, moved", asked, []string{mover, "rename"}, []string{"w/x/Y", "w/moved"}, "w/x/y", false},
		{"beneath another, asked in other letters, swapped", asked, []string{mover, "swap"}, []string{"w/x/Y", "b/in"}, "w/x/y", false},
		{"the folder between two, asked in other letters, made again as a folder", asked, []string{shaper, "mkdir"}, []string{"w/X"}, "w/x", true},
		{"the folder between two, asked in other letters, made again as a link", asked, []string{shaper, "symlink"}, []string{"w/X"}, "w/x", true},
		{"the folder between two, asked in other letters, moved", asked, []string{mover, "rename"}, []string{"w/X", "w/moved"}, "w/x", false},
		{"the folder between two, asked in other letters, swapped", asked, []string{mover, "swap"}, []string{"w/X", "b/in"}, "w/x", false},
		{"beneath another, asked by its accent the other way, made again as a folder", accent, []string{shaper, "mkdir"}, []string{"w/x/cafe\u0301"}, "w/x/caf\u00e9", true},
		{"beneath another, asked by \u00e9 as \u00c9, made again as a folder", accent, []string{shaper, "mkdir"}, []string{"w/x/caf\u00c9"}, "w/x/caf\u00e9", true},
	}
	onVolume := map[string]bool{
		"other letters":    finds(t, realTemp(t), "letters", "LETTERS"),
		"accent":           finds(t, realTemp(t), "caf\u00e9", "cafe\u0301"),
		"\u00e9 as \u00c9": finds(t, realTemp(t), "caf\u00e9", "caf\u00c9"),
	}
	ran := 0
	for _, r := range rows {
		if slices.ContainsFunc(slices.Collect(maps.Keys(onVolume)), func(s string) bool { return strings.Contains(r.claim, s) && !onVolume[s] }) {
			t.Logf("%s: left out, as this volume tells the two apart", r.claim)
			continue
		}
		ran++
		for _, held := range []bool{false, true} {
			dir := realTemp(t, r.g.made...)
			for _, l := range r.g.links {
				if err := os.Symlink("elsewhere", filepath.Join(dir, l)); err != nil {
					t.Fatal(err)
				}
			}
			folder := filepath.Join(dir, r.held)
			before, err := os.Lstat(folder)
			if err != nil {
				t.Fatal(err)
			}
			args := slices.Clone(r.call)
			for _, p := range r.paths {
				args = append(args, filepath.Join(dir, p))
			}
			removed := func() error { return nil }
			if r.again {
				ready, turn := filepath.Join(dir, "b/ready"), filepath.Join(dir, "b/turn")
				args = append(args, ready, turn)
				removed = removedInTurn(t, folder, ready, turn)
			}
			code, said := behindGrants(t, dir, r.g, held, args)
			if err := removed(); err != nil {
				t.Fatalf("%s: the folder was not removed from outside: %v", r.claim, err)
			}
			after, err := os.Lstat(folder)
			switch {
			case !held && code != 0:
				t.Errorf("%s, with no block: exit %d: %s; want the call made, or the row proves nothing", r.claim, code, said)
			case held && code != moverDenied:
				t.Errorf("%s, behind the block: exit %d: %s; want exit %d, EPERM", r.claim, code, said, moverDenied)
			case held && r.again && !errors.Is(err, fs.ErrNotExist):
				t.Errorf("%s, behind the block: %v is at the folder's name, %v; want nothing", r.claim, after, err)
			case held && !r.again && (err != nil || !os.SameFile(before, after)):
				t.Errorf("%s, behind the block: %v is at the folder's name, %v; want the same folder", r.claim, after, err)
			case held:
				t.Logf("%s, behind the block: %s", r.claim, said)
			}
		}
	}
	if ran < 13 {
		t.Fatalf("ran %d rows", ran)
	}
}

// removedInTurn makes the FIFOs ready and turn, and removes folder, with what is in it, once ready is
// written, then writes turn. What it returns is called when the program has ended, and gives why folder
// was not removed. The test holds both ends of each FIFO, so no open waits, and a program that ended
// before its turn leaves nothing waiting.
func removedInTurn(t *testing.T, folder, ready, turn string) func() error {
	t.Helper()
	ends := make([]*os.File, 0, 2)
	for _, p := range []string{ready, turn} {
		if err := unix.Mkfifo(p, 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		ends = append(ends, f)
	}
	done := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(ends[0], make([]byte, 1))
		if err == nil {
			err = os.RemoveAll(folder)
		}
		_, werr := ends[1].Write([]byte("t"))
		done <- errors.Join(err, werr)
	}()
	return func() error {
		_, err := ends[0].Write([]byte("e"))
		return errors.Join(err, <-done, ends[0].Close(), ends[1].Close())
	}
}

// TestBehindTheMacBlockEverythingBeneathAReadWriteFolderIsStillMade: on macOS a program behind
// RunHolding makes, writes, moves and removes files and folders beneath a read-write folder, saves a
// file by a rename over it, and removes and makes again a folder beneath it. os.MkdirAll of the
// read-write folder itself is nil, and mkdir(2) of it is EEXIST, as with no block, so a program that
// makes sure its folder is there runs on.
//
// What it costs when this fails: a program that writes only beneath its folder, or makes sure the
// folder is there first, fails behind the block.
func TestBehindTheMacBlockEverythingBeneathAReadWriteFolderIsStillMade(t *testing.T) {
	t.Parallel()
	g := grants{made: []string{"a"}, readWrite: []string{"a"}}
	rows := []struct {
		claim, call string
		code        int
	}{
		{"every change beneath the folder", "beneath", 0},
		{"os.MkdirAll of the folder that is there", "mkdirall", 0},
		{"mkdir of the folder that is there", "mkdir", shaperThere},
	}
	for _, r := range rows {
		for _, held := range []bool{false, true} {
			dir := realTemp(t, g.made...)
			if code, said := behindGrants(t, dir, g, held, []string{shaper, r.call, filepath.Join(dir, "a")}); code != r.code {
				t.Errorf("%s, block %t: exit %d: %s; want exit %d", r.claim, held, code, said, r.code)
			}
		}
	}
	if len(rows) < 3 {
		t.Fatalf("ran %d rows", len(rows))
	}
}

// TestOnThisMacTheDisksNameOfAFolderIsTheOneItWasMadeWith: folderName gives a folder's real path as
// it was made, for a path in other letters too on a volume that takes them, and refuses a path where
// nothing is, one that is a file, and one with a link in it.
//
// What it costs when this fails: the block holds in place a name that is no folder's, and the folder
// the caller named is not held.
func TestOnThisMacTheDisksNameOfAFolderIsTheOneItWasMadeWith(t *testing.T) {
	t.Parallel()
	dir := realTemp(t, "made")
	made := filepath.Join(dir, "made")
	asked := []string{made}
	if finds(t, dir, "letters", "LETTERS") {
		asked = append(asked, filepath.Join(dir, "MADE"))
	}
	for _, p := range asked {
		if got, err := (darwinKernel{}).folderName(p); err != nil || got != made {
			t.Errorf("the disk's name of %s is %q, %v; want %q", p, got, err, made)
		}
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := errors.Join(os.Mkdir(filepath.Join(made, "in"), 0o700), os.Symlink(made, link)); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, filepath.Join(dir, "gone"), link, filepath.Join(link, "in")} {
		if got, err := (darwinKernel{}).folderName(p); err == nil {
			t.Errorf("the disk's name of %s, no folder or one through a link, is %q; want an error", p, got)
		}
	}
}

// TestOnThisMacAFolderNamedThroughALinkOrDotsBeneathAReadWriteOneIsRefused: with real folders and links,
// a folder whose name goes through a link beneath a read-write folder of the call, or leaves a folder
// beneath one by "..", is ErrUsage from Check naming that place, also where only the disk's names say it
// is beneath, on a volume that takes other letters; behind RunHolding the program is not run. The same
// folders by their real paths are nil from Check, the control. A folder that is not there matches
// fs.ErrNotExist, and is called a folder.
//
// What it costs when this fails: a folder is granted that the caller did not name by its real path.
func TestOnThisMacAFolderNamedThroughALinkOrDotsBeneathAReadWriteOneIsRefused(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		t.Fatal(err)
	}
	made := []string{"w/a", "s/x"}
	dir := realTemp(t, made...)
	linked := func(dir string) {
		for at, to := range map[string]string{"w/l": "s", "w/back": "w"} {
			if err := os.Symlink(filepath.Join(dir, to), filepath.Join(dir, at)); err != nil {
				t.Fatal(err)
			}
		}
	}
	linked(dir)
	rows := []struct {
		claim, place string
		readWrite    []string
	}{
		{"a link on the way", "w/l", []string{"w", "w/l/x"}},
		{"a link to the folder it is in", "w/back", []string{"w/back"}},
		{"dots", "w/a", []string{"w/a/.."}},
	}
	if finds(t, dir, "letters", "LETTERS") {
		rows = append(rows, struct {
			claim, place string
			readWrite    []string
		}{"a link in other letters", "W/l", []string{"w", "W/l/x"}})
	} else {
		t.Log("a link in other letters: left out, as this volume tells the two apart")
	}
	check := func(readWrite []string) error {
		f := Folders{ReadOnly: []string{filepath.Dir(self)}}
		for _, d := range readWrite {
			f.ReadWrite = append(f.ReadWrite, dir+"/"+d)
		}
		_, err := Check(f, self)
		return err
	}
	for _, r := range rows {
		if err := check(r.readWrite); !errors.Is(err, ErrUsage) || errors.Is(err, ErrNoBlock) || !strings.Contains(err.Error(), `is named through "`+dir+"/"+r.place+`"`) {
			t.Errorf("%s: Check: %v; want ErrUsage, never ErrNoBlock, naming %s", r.claim, err, r.place)
		}
		if strings.Contains(r.claim, "dots") {
			continue // behindGrants cleans the text of a path
		}
		own := realTemp(t, made...)
		linked(own)
		if code, said := behindGrants(t, own, grants{readWrite: r.readWrite}, true, []string{shaper, "mkdir", filepath.Join(own, "w", "new")}); code != childUsage || !strings.Contains(said, `is named through "`) {
			t.Errorf("%s: RunHolding: exit %d: %s; want exit %d and the place named", r.claim, code, said, childUsage)
		}
		if _, err := os.Lstat(filepath.Join(own, "w", "new")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: the program ran: %v", r.claim, err)
		}
	}
	for _, real := range [][]string{{"w", "s/x"}, {"w"}} {
		if err := check(real); err != nil {
			t.Errorf("by the real paths %q: Check: %v, want nil", real, err)
		}
	}
	if err := check([]string{"w/gone"}); !errors.Is(err, ErrUsage) || !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "the read-write folder ") {
		t.Errorf("a folder that is not there: Check: %v; want ErrUsage matching fs.ErrNotExist, calling it a folder", err)
	}
	if len(rows) < 3 {
		t.Fatalf("ran %d rows", len(rows))
	}
}

// TestOnThisMacAFolderByItsPathOnTheDataVolumeIsTheSameFolder: beside a read-write folder named by its
// usual path, two folders named by their paths on the volume macOS keeps its data on are ErrUsage from
// Check, never ErrNoBlock: a read-only folder beneath it, and a second read-write folder whose name goes
// through a link beneath it, which the error says. That second folder by its usual real path is nil, the
// control. Beneath /private/var, which is on that volume, a path there that is not the same folder fails
// the test; elsewhere the test is then left out, and says so.
//
// What it costs when this fails: a folder the caller named read-only is written, or one is granted that
// the caller did not name by its real path.
func TestOnThisMacAFolderByItsPathOnTheDataVolumeIsTheSameFolder(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err == nil {
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		t.Fatal(err)
	}
	dir := realTemp(t, "w/ro", "s/x")
	if err := os.Symlink(filepath.Join(dir, "s"), filepath.Join(dir, "w/l")); err != nil {
		t.Fatal(err)
	}
	other := "/System/Volumes/Data" + dir
	here, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if there, err := os.Stat(other); err != nil || !os.SameFile(here, there) {
		if strings.HasPrefix(dir, "/private/var/") {
			t.Fatalf("%s is not the same folder as %s: %v", other, dir, err)
		}
		t.Logf("left out, as %s is not the same folder here: %v", other, err)
		return
	}
	for _, r := range []struct {
		claim, said         string
		readWrite, readOnly []string
	}{
		{"a read-only folder beneath it", "the read-only folder ", nil, []string{other + "/w/ro"}},
		{"a folder through a link beneath it", `is named through "`, []string{other + "/w/l/x"}, nil},
	} {
		f := Folders{ReadWrite: append([]string{dir + "/w"}, r.readWrite...), ReadOnly: append([]string{filepath.Dir(self)}, r.readOnly...)}
		if _, err := Check(f, self); !errors.Is(err, ErrUsage) || errors.Is(err, ErrNoBlock) || !strings.Contains(err.Error(), r.said) {
			t.Errorf("%s: Check: %v; want ErrUsage, never ErrNoBlock, saying %s", r.claim, err, r.said)
		}
	}
	if _, err := Check(Folders{ReadWrite: []string{dir + "/w", dir + "/s/x"}, ReadOnly: []string{filepath.Dir(self)}}, self); err != nil {
		t.Errorf("the second folder by its usual path: Check: %v, want nil", err)
	}
}

// TestTheMacProfileGrantsNothingWhereALinkGivenAsAFolderLeads: behind the profile that holds files,
// given the path of a link as its read-write folder, cp is refused a copy into the folder the link leads
// to, which stays empty; given that folder's own path, the same copy is made, the control.
//
// What it costs when this fails: a folder is granted that no caller named by its real path.
func TestTheMacProfileGrantsNothingWhereALinkGivenAsAFolderLeads(t *testing.T) {
	t.Parallel()
	for _, r := range []struct {
		given string
		code  int
	}{{"link", 1}, {"target", 0}} {
		dir := realTemp(t, "from", "target")
		src, dst := filepath.Join(dir, "from/file"), filepath.Join(dir, "target/file")
		if err := os.WriteFile(src, []byte("held"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(dir, "target"), filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
		profile, params := macosHolding(named{readWrite: []string{filepath.Join(dir, r.given)}, readOnly: []string{"/bin", filepath.Join(dir, "from")}}, nil)
		argv := slices.Concat([]string{sandboxProgram}, params, []string{"-p", profile, "/bin/cp", src, dst})
		code, said := started(t, []string{"PATH=/usr/bin:/bin"}, argv)
		if code != r.code || r.code != 0 && !strings.Contains(said, "Operation not permitted") {
			t.Errorf("given the %s: exit %d: %s; want exit %d", r.given, code, said, r.code)
		}
		if made := copied(t, src, dst); made != (r.code == 0) {
			t.Errorf("given the %s: the copy was made: %t; want %t", r.given, made, r.code == 0)
		}
	}
}
