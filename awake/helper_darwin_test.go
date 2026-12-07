package awake

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

func TestCaffeinateIsFoundByItsPathAloneAndHoldsIdleSleepForThePid(t *testing.T) {
	t.Parallel()
	argv, err := caffeinateArgv(42, caffeinate)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/usr/bin/caffeinate", "-i", "-w", "42"}; !slices.Equal(argv, want) {
		t.Errorf("argv = %q, want %q", argv, want)
	}
	for _, path := range []string{filepath.Join(t.TempDir(), "caffeinate"), t.TempDir()} {
		if argv, err := caffeinateArgv(42, path); !errors.Is(err, errors.ErrUnsupported) || argv != nil {
			t.Errorf("caffeinateArgv(%s) = %q, %v; want nil and errors.ErrUnsupported", path, argv, err)
		}
	}
}
