//go:build linux || darwin

package sandbox

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec" //nolint:depguard // cli.process.1: the row's program starts a child with no input named, which os/exec gives the null device, as a program behind the block does
	"path/filepath"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: the row's program opens a device by open(2) itself, so a refusal is the kernel's errno and no library's
	"testing"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the row's program asks a device for its window's size by ioctl(2), in x/sys alone
)

// opener is the first argument that makes the test binary a program that opens what is at a path: a
// call, as openerCall lists them, and the path. Its exit is 0 when the call is made, openerRefused when it
// is refused with the errno the files block refuses with, and openerFailed for any other error, each
// written to stdout.
const opener = "sandbox-opener"

// The opener's exits when the call is not made.
const (
	openerRefused = 1
	openerFailed  = 4
)

// openerCall makes the call args[0] names on args[1], and writes to out why when it is not made: read,
// write, both (one descriptor to read and write), redirect (the open of a shell's >, which makes the
// file or cuts it to nothing), list (a folder's names), child (the program at the path, started with
// no input and no output named), terminal (whether the device is a terminal, which the null device
// answers with ENOTTY, taken as made) or nothing, which is what that child does.
func openerCall(out io.Writer, args []string) int {
	if len(args) != 2 {
		_, _ = fmt.Fprintln(out, "the opener takes a call and a path")
		return openerFailed
	}
	p := args[1]
	var err error
	switch args[0] {
	case "read":
		err = openedFor(p, syscall.O_RDONLY)
	case "write":
		err = openedFor(p, syscall.O_WRONLY)
	case "both":
		err = openedFor(p, syscall.O_RDWR)
	case "redirect":
		err = openedFor(p, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_TRUNC)
	case "list":
		_, err = os.ReadDir(p)
	case "child":
		err = exec.Command(p, opener, "nothing", p).Run() //nolint:gosec,noctx // the test binary itself, which exits at once
	case "terminal":
		err = askedForATerminal(p)
	case "nothing":
	default:
		err = fmt.Errorf("no call %q", args[0])
	}
	if err == nil {
		return 0
	}
	_, _ = fmt.Fprintln(out, err)
	if errors.Is(err, filesRefusal) {
		return openerRefused
	}
	return openerFailed
}

// askedForATerminal opens p and asks it for its window's size, and is nil when it answers that it is no
// terminal. An open that fails is not the question refused, so its errno is not in the error.
func askedForATerminal(p string) error {
	fd, err := syscall.Open(p, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return errors.New("the device did not open, so it was asked nothing: " + err.Error())
	}
	if _, err = unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ); errors.Is(err, unix.ENOTTY) {
		err = nil
	}
	return errors.Join(err, syscall.Close(fd))
}

// openedFor opens p with flags, and reads up to one byte and writes one, as the flags let it.
func openedFor(p string, flags int) error {
	fd, err := syscall.Open(p, flags|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return &os.PathError{Op: "open", Path: p, Err: err}
	}
	if mode := flags & syscall.O_ACCMODE; mode != syscall.O_WRONLY {
		_, err = syscall.Read(fd, make([]byte, 1))
	}
	if mode := flags & syscall.O_ACCMODE; mode != syscall.O_RDONLY && err == nil {
		_, err = syscall.Write(fd, []byte{'x'})
	}
	return errors.Join(err, syscall.Close(fd))
}

// openRow is one call of the opener: what it is, the folder held read-only beside the program's own,
// the call and its path, and whether the block lets it through.
type openRow struct {
	claim, readOnly, call, path string
	made                        bool
}

// openRows runs each row's call with no block, the control, which must go through, and behind
// RunHolding, held to the folder of the report, read-write, and to the row's folder and the
// program's own, read-only, where it goes through or is refused as the row says.
func openRows(t *testing.T, prog, report string, rows []openRow) {
	t.Helper()
	for _, r := range rows {
		if code, said := started(t, []string{"PATH=/usr/bin:/bin"}, []string{prog, opener, r.call, r.path}); code != 0 {
			t.Errorf("%s, with no block: exit %d: %s; want it made, or the row proves nothing", r.claim, code, strings.TrimSpace(said))
		}
		want := openerRefused
		if r.made {
			want = 0
		}
		if code, said := heldRun(t, report, r.readOnly, prog, []string{opener, r.call, r.path}); code != want {
			t.Errorf("%s, behind the block: exit %d: %s; want exit %d (0 is made, %d refused with %v)", r.claim, code, said, want, openerRefused, filesRefusal)
		} else {
			t.Logf("%s, behind the block: exit %d %s", r.claim, code, said)
		}
	}
	if len(rows) == 0 {
		t.Fatal("no rows ran")
	}
}

// TestAHeldProgramOpensTheNullDeviceAndNoOther: a copy of the test binary behind RunHolding, with
// /dev in none of its folders, reads the null device, writes it, opens it for both, opens it as a
// shell's redirect does, and starts a child with no input and no output named, which os/exec gives the
// null device. It is refused /dev/zero, which everybody may read and write, to read and to write, the
// list of /dev, and a file named null in a folder outside its own. With /dev held read-only it still
// writes the null device, and is refused a write of /dev/zero. With no block each call is made, the
// control.
//
// What it costs when this fails: a held program that throws its output away, or starts a child with no
// input, fails, or the block opens a device or a file beside the null device.
func TestAHeldProgramOpensTheNullDeviceAndNoOther(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := realTemp(t, "bin", "rw", "ro", "out")
	at := func(name string) string { return filepath.Join(dir, name) }
	prog, ro, namesake := copyOf(t, self, at("bin")), at("ro"), at("out/null")
	if err := os.WriteFile(namesake, []byte("kept\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(Folders{ReadWrite: []string{at("rw")}, ReadOnly: []string{ro, at("bin")}}, prog); err != nil {
		t.Fatalf("Check of the opener held to %s, %s and %s: %v, want the block", at("rw"), ro, at("bin"), err)
	}
	openRows(t, prog, at("rw/report"), []openRow{
		{"a read of the null device", ro, "read", os.DevNull, true},
		{"a write of the null device", ro, "write", os.DevNull, true},
		{"the null device opened to read and write", ro, "both", os.DevNull, true},
		{"a shell's redirect to the null device", ro, "redirect", os.DevNull, true},
		{"a child started with no input named", ro, "child", prog, true},
		{"a read of /dev/zero", ro, "read", "/dev/zero", false},
		{"a write of /dev/zero", ro, "write", "/dev/zero", false},
		{"the list of /dev", ro, "list", "/dev", false},
		{"a read of a file named null in another folder", ro, "read", namesake, false},
		{"a write of a file named null in another folder", ro, "write", namesake, false},
		{"a write of the null device with /dev held read-only", "/dev", "write", os.DevNull, true},
		{"a write of /dev/zero with /dev held read-only", "/dev", "write", "/dev/zero", false},
	})
}
