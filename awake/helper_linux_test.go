package awake

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSystemdInhibitIsFoundByItsPathAloneAndHoldsSleepAndIdleWhileTailWaits(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	says := func(on bool, err error) func() (bool, error) { return func() (bool, error) { return on, err } }
	inh, tl, booted := file("systemd-inhibit"), file("tail"), says(true, nil)
	argv, err := inhibitArgv(42, "app", inh, tl, booted)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{inh, "--what=sleep:idle", "--mode=block", "--who=app", "--why=pid 42 runs", "/bin/sh", "-c", `echo held && exec "$1" --pid="$2" -f /dev/null`, "sh", tl, "42"}
	if !slices.Equal(argv, want) {
		t.Errorf("argv = %q, want %q", argv, want)
	}
	missing := filepath.Join(dir, "none")
	for _, c := range []struct {
		what, path, tail string
		booted           func() (bool, error)
	}{
		{"no systemd-inhibit", missing, tl, booted},
		{"no tail", inh, missing, booted},
		{"a folder in the program's place", dir, tl, booted},
		{"systemd is not the init", inh, tl, says(false, nil)},
		{"whether systemd is the init could not be read", inh, tl, says(false, os.ErrPermission)},
	} {
		if argv, err := inhibitArgv(42, "app", c.path, c.tail, c.booted); !errors.Is(err, errors.ErrUnsupported) || argv != nil {
			t.Errorf("%s: inhibitArgv = %q, %v; want nil and errors.ErrUnsupported", c.what, argv, err)
		}
	}
}
