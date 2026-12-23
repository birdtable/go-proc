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

// TestOnMacOSTheNullDeviceIsToldByItsNumberAndNoLink: isNull takes /dev/null, the control, and refuses by
// its name a regular file, /dev/zero, another character device, and a link to /dev/null, saying it is not
// the null device, and a name where nothing is with ENOENT.
//
// What it costs when this fails: whatever stands where the null device should be is granted to every
// held program to read and write.
func TestOnMacOSTheNullDeviceIsToldByItsNumberAndNoLink(t *testing.T) {
	t.Parallel()
	dir := realTemp(t)
	file, link := filepath.Join(dir, "null"), filepath.Join(dir, "link")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(nullPath, link); err != nil {
		t.Fatal(err)
	}
	if err := isNull(nullPath); err != nil {
		t.Fatalf("the control, %s: %v", nullPath, err)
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
		if err := isNull(r.name); !errors.Is(err, r.want) || !strings.Contains(err.Error(), r.name) {
			t.Errorf("%s: %v, want it refused by its name with %v", r.claim, err, r.want)
		}
	}
}
