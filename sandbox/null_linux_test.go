//go:build linux

package sandbox

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: openNull gives a descriptor, which the rows close by close(2), as the code that asks for it does
	"testing"
)

// TestTheNullDeviceIsGrantedOnlyWhenItIsTheNullDevice: openNull opens /dev/null, the control, and
// refuses by its name a regular file, /dev/zero, another character device, and a link to /dev/null,
// each of which opens as itself, saying it is not the null device, and a name where nothing is with
// ENOENT.
//
// What it costs when this fails: whatever stands where the null device should be is granted to every
// held program to read and write.
func TestTheNullDeviceIsGrantedOnlyWhenItIsTheNullDevice(t *testing.T) {
	t.Parallel()
	dir := realTemp(t)
	file, link := filepath.Join(dir, "null"), filepath.Join(dir, "link")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(nullPath, link); err != nil {
		t.Fatal(err)
	}
	fd, err := openNull(nullPath)
	if err != nil {
		t.Fatalf("the control, %s: %v", nullPath, err)
	}
	if err := syscall.Close(fd); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct {
		claim, name string
		want        error
	}{
		{"a regular file", file, errNotNull},
		{"another device", "/dev/zero", errNotNull},
		{"a link to the null device", link, errNotNull},
		{"a name where nothing is", filepath.Join(dir, "gone"), fs.ErrNotExist},
	} {
		fd, err := openNull(r.name)
		if err == nil {
			_ = syscall.Close(fd)
		}
		if !errors.Is(err, r.want) || !strings.Contains(err.Error(), r.name) {
			t.Errorf("%s: %v, want it refused by its name with %v", r.claim, err, r.want)
		}
	}
}

// TestAHeldProgramAsksTheNullDeviceNoTerminalQuestion: on Linux a program behind RunHolding opens the
// null device and asks it for its window's size, which is refused with EACCES: Landlock's right to an
// ioctl on a device is not granted. With no block the device answers ENOTTY, the control.
//
// What it costs when this fails: the null device is granted a right more than to read and write it.
func TestAHeldProgramAsksTheNullDeviceNoTerminalQuestion(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := realTemp(t, "bin", "rw", "ro")
	prog := copyOf(t, self, filepath.Join(dir, "bin"))
	openRows(t, prog, filepath.Join(dir, "rw", "report"), []openRow{
		{"a terminal question on the null device", filepath.Join(dir, "ro"), "terminal", nullPath, false},
	})
}
