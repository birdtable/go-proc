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
	inh, tl, booted := file("systemd-inhibit"), file("tail"), t.TempDir()
	argv, err := inhibitArgv(42, "app", inh, tl, booted)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{inh, "--what=sleep:idle", "--mode=block", "--who=app", "--why=pid 42 runs", "/bin/sh", "-c", `echo held && exec "$1" --pid="$2" -f /dev/null`, "sh", tl, "42"}
	if !slices.Equal(argv, want) {
		t.Errorf("argv = %q, want %q", argv, want)
	}
	missing := filepath.Join(dir, "none")
	for _, c := range [][3]string{
		{missing, tl, booted},  // no systemd-inhibit
		{inh, missing, booted}, // no tail
		{dir, tl, booted},      // a folder in the program's place
		{inh, tl, missing},     // systemd is not the init
		{inh, tl, inh},         // the init's folder is a file
	} {
		if argv, err := inhibitArgv(42, "app", c[0], c[1], c[2]); !errors.Is(err, errors.ErrUnsupported) || argv != nil {
			t.Errorf("inhibitArgv(%q) = %q, %v; want nil and errors.ErrUnsupported", c, argv, err)
		}
	}
}
