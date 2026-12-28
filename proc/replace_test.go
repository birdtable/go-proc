package proc

import (
	"errors"
	"path/filepath"
	"testing"
)

// TestReplaceRefusesAPathThatIsNotAbsoluteAndANUL: an empty path, a bare name and a relative path, and a
// NUL in the path, an argument or a variable of the environment, are each refused for what they are on
// every system, with ErrRefused and not ErrNotStarted. Each path that is absolute names no file, so a
// refusal left out replaces nothing here.
//
// What it costs when this fails: which program runs depends on the caller's folder, or a name with a NUL
// in it is cut short to another program's.
func TestReplaceRefusesAPathThatIsNotAbsoluteAndANUL(t *testing.T) {
	t.Parallel()
	none := filepath.Join(t.TempDir(), "none")
	for _, row := range []struct {
		name, path    string
		args, environ []string
		want          error
	}{
		{"an empty path", "", nil, nil, errEmptyPath},
		{"a bare name", "none", nil, nil, errNotAbsolute},
		{"a path from this folder", filepath.Join(".", "a", "none"), nil, nil, errNotAbsolute},
		{"a path from the folder above", filepath.Join("..", "none"), nil, nil, errNotAbsolute},
		{"a NUL in the path", none + "\x00x", nil, nil, errNUL},
		{"a NUL in an argument", none, []string{"a", "b\x00c"}, nil, errNUL},
		{"a NUL in the environment", none, nil, []string{"A=b\x00c"}, errNUL},
	} {
		if err := Replace(row.path, row.args, row.environ); !errors.Is(err, row.want) || !errors.Is(err, ErrRefused) || errors.Is(err, ErrNotStarted) {
			t.Errorf("%s: %v, want %v", row.name, err, row.want)
		}
	}
}
