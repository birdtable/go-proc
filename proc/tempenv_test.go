package proc

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TempEnv is TMPDIR=dir, TMP=dir and TEMP=dir, in that order, on every system, each naming dir as
// given, and a new list at each call.
//
// What it costs when this fails: a child reads its temp folder from a name TempEnv leaves out, the
// caller's own, or a name is given twice and which value the child reads depends on its runtime.
func TestTempEnvIsTheThreeTempNamesAtDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	env, err := TempEnv(dir)
	if err != nil {
		t.Fatalf("TempEnv(%q): %v", dir, err)
	}
	want := []string{"TMPDIR=" + dir, "TMP=" + dir, "TEMP=" + dir}
	if !slices.Equal(env, want) {
		t.Fatalf("TempEnv(%q) is %q, want %q", dir, env, want)
	}
	env[0] = "TMPDIR=changed"
	if again, _ := TempEnv(dir); !slices.Equal(again, want) {
		t.Errorf("a change to one call's list reached the next: %q", again)
	}
}

// TempEnv refuses an empty or relative folder with an error that wraps ErrTempEnv and names it,
// and gives no list.
//
// What it costs when this fails: a child reads a relative temp folder against its own Dir, so its
// temp files land in the folder it works in, or an empty TMPDIR sends it back to the system's.
func TestTempEnvRefusesAnEmptyOrRelativeFolder(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{"", "rel/tmp", "tmp"} {
		env, err := TempEnv(dir)
		if !errors.Is(err, ErrTempEnv) || !errors.Is(err, errTempEnvDir) || env != nil {
			t.Errorf("TempEnv(%q) = %q, %v; want no list and %v", dir, env, err, errTempEnvDir)
			continue
		}
		if !strings.Contains(err.Error(), strconv.Quote(dir)) {
			t.Errorf("the error %q does not name %q", err, dir)
		}
	}
}

// A child run with Bare's environment and TempEnv's after it reads os.TempDir at dir, though Bare
// keeps no home for it.
//
// What it costs when this fails: a name of Bare's wins over TempEnv's, so the child writes its temp
// files in the system's temp folder, where the caller neither counts nor prunes them.
func TestAChildGivenTempEnvReadsItsTempFolderAtDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	add, err := TempEnv(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := helperCmd(t, "tempdir")
	c.Env = append(c.Env, add...)
	r, err := Run(context.Background(), c)
	if err != nil || r.Code != 0 {
		t.Fatalf("the child: %v, code %d, stderr %q", err, r.Code, r.Stderr)
	}
	if got := string(r.Stdout); got != dir {
		t.Errorf("the child's os.TempDir is %q, want %q", got, dir)
	}
}
