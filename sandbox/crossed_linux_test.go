//go:build linux

package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: the namer asks prctl(2) for its own no_new_privs, as the block sets it by the same call
	"testing"
)

// namer is the first argument that makes the test binary a caller of RunHolding whose folders the row
// names as it likes, in a process of its own: a report, a program, and each folder after its list's word
// and a colon. The program's own folder is read-only.
const namer = "sandbox-namer"

// The words before the colon.
const (
	nameReadWrite = "read-write"
	nameReadOnly  = "read-only"
	nameProbe     = "probe"
)

// foldersOf is the folders words name, each after its list's word and a colon.
func foldersOf(words []string) Folders {
	var f Folders
	for _, w := range words {
		switch kind, name, _ := strings.Cut(w, ":"); kind {
		case nameReadWrite:
			f.ReadWrite = append(f.ReadWrite, name)
		case nameReadOnly:
			f.ReadOnly = append(f.ReadOnly, name)
		case nameProbe:
			f.Probe = name
		}
	}
	return f
}

// nameds is the namer's exit when its program did not run, with why in the report, as answered gives it,
// after whether no_new_privs, the first step of the block, is set on the thread that asked.
func nameds(args []string) int {
	if len(args) < 3 {
		return childFailed
	}
	runtime.LockOSThread()
	report, prog := args[0], args[1]
	f := foldersOf(args[2:])
	f.ReadOnly = append(f.ReadOnly, filepath.Dir(prog))
	err := RunHolding(f, prog, nil, nil)
	set, _, _ := syscall.RawSyscall(syscall.SYS_PRCTL, prGetNoNewPrivs, 0, 0)
	return answered(report, fmt.Errorf("no_new_privs %d, ErrNoBlock %t: %w", set, errors.Is(err, ErrNoBlock), err))
}

// shortTemp is a folder of the test's own under /tmp, by its real path, short enough for the probe's
// sockets, with each of names made beneath it.
func shortTemp(t *testing.T, names ...string) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "n")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.MkdirAll(filepath.Join(dir, n), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestOnThisLinuxAFolderNamedThroughALinkOrDotsBeneathAReadWriteOneIsRefused: with real folders and
// links, a folder of either list, or the probe's, whose name goes through a link beneath a read-write
// folder of the call, or leaves a folder beneath one by "..", is ErrUsage from Check and from RunHolding,
// never ErrNoBlock, naming it, that place and its real path, and no_new_privs, the block's first step, is
// not set. One named through a link or a ".." beneath none, a read-write folder beneath another, and the
// real paths are nil from Check, and behind RunHolding the program runs.
//
// What it costs when this fails: a folder is granted that the caller did not name by its real path, or
// a caller that names one through a link outside its folders is refused.
func TestOnThisLinuxAFolderNamedThroughALinkOrDotsBeneathAReadWriteOneIsRefused(t *testing.T) {
	t.Parallel()
	dir := shortTemp(t, "w/a", "w2", "s/x", "o/a", "prog")
	for at, to := range map[string]string{"w/l": dir + "/s", "w/back": dir + "/w", "w2/l": dir + "/s", "o/k": dir + "/w/l", "o/s": dir + "/s", "o/dots": "../w/a/.."} {
		if err := os.Symlink(to, filepath.Join(dir, at)); err != nil {
			t.Fatal(err)
		}
	}
	prog := copyProgram(t, filepath.Join(dir, "prog"))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// words is the row's folders beneath dir, never cleaned, as cleaning takes the dots out.
	words := func(names []string) []string {
		var out []string
		for _, n := range names {
			kind, name, _ := strings.Cut(n, ":")
			out = append(out, kind+":"+dir+"/"+name)
		}
		return out
	}
	check := func(names []string) error {
		f := foldersOf(words(names))
		f.ReadOnly = append(f.ReadOnly, filepath.Dir(prog))
		_, err := Check(f, prog)
		return err
	}
	run := func(names []string) (int, string) {
		report := filepath.Join(realTemp(t), "report")
		code, said := started(t, []string{"PATH=/usr/bin:/bin"}, append([]string{self, namer, report, prog}, words(names)...))
		why, _ := os.ReadFile(report)
		return code, string(why) + said
	}
	refused := []struct {
		claim             string
		names             []string // the last is the one refused
		kind, place, real string
	}{
		{"a link on the way", []string{"read-write:w", "read-write:w/l/x"}, nameReadWrite, "w/l", "s/x"},
		{"a read-only folder, a link on the way", []string{"read-write:w", "read-only:w/l/x"}, nameReadOnly, "w/l", "s/x"},
		{"the probe's folder, a link on the way", []string{"read-write:w", "probe:w/l/x"}, nameProbe, "w/l", "s/x"},
		{"a link outside that leads to one", []string{"read-write:w", "read-write:o/k/x"}, nameReadWrite, "w/l", "s/x"},
		{"a link to the folder it is in, alone", []string{"read-write:w/back"}, nameReadWrite, "w/back", "w"},
		{"dots, alone", []string{"read-write:w/a/.."}, nameReadWrite, "w/a", "w"},
		{"dots in a link's target, alone", []string{"read-write:o/dots"}, nameReadWrite, "w/a", "w"},
		{"dots that lead outside", []string{"read-write:w", "read-write:w/a/../../s"}, nameReadWrite, "w/a", "s"},
		{"a read-only folder, dots", []string{"read-write:w", "read-only:w/a/../../s"}, nameReadOnly, "w/a", "s"},
		{"the probe's folder, dots", []string{"read-write:w", "probe:w/a/../../s"}, nameProbe, "w/a", "s"},
	}
	for _, r := range refused {
		_, name, _ := strings.Cut(r.names[len(r.names)-1], ":")
		says := []string{`the ` + r.kind + ` folder "` + dir + "/" + name + `" is named through "` + dir + "/" + r.place + `"`, `by its real path "` + dir + "/" + r.real + `"`}
		err := check(r.names)
		if !errors.Is(err, ErrUsage) || errors.Is(err, ErrNoBlock) {
			t.Errorf("Check: %s: %v; want ErrUsage, never ErrNoBlock", r.claim, err)
		}
		code, said := run(r.names)
		if code != childUsage || !strings.HasPrefix(said, "no_new_privs 0, ErrNoBlock false: ") {
			t.Errorf("RunHolding: %s: exit %d: %s; want exit %d, no_new_privs 0 and no ErrNoBlock", r.claim, code, said, childUsage)
		}
		for _, s := range says {
			if err == nil || !strings.Contains(err.Error(), s) {
				t.Errorf("Check: %s: %v; want it to say %s", r.claim, err, s)
			}
			if !strings.Contains(said, s) {
				t.Errorf("RunHolding: %s: %s; want it to say %s", r.claim, said, s)
			}
		}
	}
	held := []struct {
		claim string
		names []string
	}{
		{"a link beneath none", []string{"read-write:w", "read-write:o/s/x"}},
		{"dots beneath none", []string{"read-write:w", "read-write:o/a/../../s"}},
		{"dots that leave the read-write folder itself", []string{"read-write:w", "read-write:w/../s"}},
		{"a link in a folder whose name begins with the read-write one's", []string{"read-write:w", "read-write:w2/l/x"}},
		{"a read-write folder beneath another", []string{"read-write:w", "read-write:w/a"}},
		{"the probe's folder, a link beneath none", []string{"read-write:w", "probe:o/s/x"}},
		{"the real paths", []string{"read-write:w", "read-only:s/x", "probe:o"}},
	}
	for _, r := range held {
		if err := check(r.names); err != nil {
			t.Errorf("Check: %s: %v; want nil", r.claim, err)
		}
		if code, said := run(r.names); code != 0 {
			t.Errorf("RunHolding: %s: exit %d: %s; want the program run, and its exit 0", r.claim, code, said)
		}
	}
	if len(refused) < 10 || len(held) < 7 {
		t.Fatalf("ran %d and %d rows", len(refused), len(held))
	}
}

// TestOnThisLinuxAFoldersNameGoesThroughFortyLinksAndNoMore: a folder named through 40 links, the
// kernel's own limit, is nil from Check, and one named through 41 is ErrUsage saying more than 40 links,
// in either list and as the probe's.
//
// What it costs when this fails: a folder the kernel would find is refused, or RunHolding holds one the
// kernel finds by no such name.
func TestOnThisLinuxAFoldersNameGoesThroughFortyLinksAndNoMore(t *testing.T) {
	t.Parallel()
	dir := shortTemp(t, "real", "w", "prog")
	prog := copyProgram(t, filepath.Join(dir, "prog"))
	// l1 leads to the folder, and each link after it to the one before, so l40 goes through 40.
	link := func(i int) string { return filepath.Join(dir, fmt.Sprintf("l%d", i)) }
	to := "real"
	for i := 1; i <= 41; i++ {
		if err := os.Symlink(to, link(i)); err != nil {
			t.Fatal(err)
		}
		to = filepath.Base(link(i))
	}
	for _, kind := range []string{nameReadWrite, nameReadOnly, nameProbe} {
		check := func(links int) error {
			f := foldersOf([]string{nameReadWrite + ":" + filepath.Join(dir, "w"), nameReadOnly + ":" + filepath.Dir(prog), kind + ":" + link(links)})
			_, err := Check(f, prog)
			return err
		}
		if err := check(40); err != nil {
			t.Errorf("a %s folder through 40 links: %v; want nil", kind, err)
		}
		if err := check(41); !errors.Is(err, ErrUsage) || errors.Is(err, ErrNoBlock) || !strings.Contains(err.Error(), "more than 40 links") {
			t.Errorf("a %s folder through 41 links: %v; want ErrUsage, never ErrNoBlock, saying more than 40 links", kind, err)
		}
	}
}
