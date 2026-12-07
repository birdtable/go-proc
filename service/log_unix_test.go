//go:build unix

package service

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall" //nolint:depguard // arch.ports.23: the test makes a FIFO at the log's path with Mkfifo, which package os does not name
	"testing"
)

// TestALogPathIsOwnerOnly: on Linux and macOS, a plan rendered from a description with a Log
// writes no file of the log; its install makes the log owner-only (0600) and empty where none was,
// keeps a regular 0600 one as it was, and refuses with ErrUsage, before any unit is written or any
// tool run, a log with a group or other permission bit, a folder, a symbolic link (to an owner-only
// file among them, which it does not follow) and a FIFO, which it does not wait on.
//
// What it costs when this fails: a service's output, which can hold what only its owner may read, is
// written where the group or others read it, or through a link to a file the caller did not name,
// or a unit is left installed whose log the package refused.
func TestALogPathIsOwnerOnly(t *testing.T) {
	t.Parallel()
	for goos, name := range map[string]string{"linux": "app", "darwin": "com.example.app"} {
		install1 := func(log string) (Plan, *system, error) {
			dir := t.TempDir()
			h := hostOf(goos, dir)
			p, err := render(h, Description{Name: name, Argv: []string{"/usr/bin/app"}, Log: log})
			if err != nil {
				t.Fatalf("%s: %v", goos, err)
			}
			fake := &system{goos: goos, files: []string{p.Files[0].Path}}
			return p, fake, install(t.Context(), h, p, fake.run)
		}
		logs := t.TempDir()

		fresh := filepath.Join(logs, goos+"-fresh.log")
		h := hostOf(goos, t.TempDir())
		if _, err := render(h, Description{Name: name, Argv: []string{"/usr/bin/app"}, Log: fresh}); err != nil {
			t.Fatalf("%s: %v", goos, err)
		}
		if _, err := os.Lstat(fresh); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: after render alone the log is %v, want none", goos, err)
		}
		if _, _, err := install1(fresh); err != nil {
			t.Errorf("%s: install with a fresh log: %v", goos, err)
		}
		if info, err := os.Lstat(fresh); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() != 0 {
			t.Errorf("%s: the log made is %v, %v; want an empty regular file, 0600", goos, info, err)
		}

		kept := filepath.Join(logs, goos+"-kept.log")
		if err := os.WriteFile(kept, []byte("before\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := install1(kept); err != nil {
			t.Errorf("%s: install with a 0600 log: %v", goos, err)
		}
		if b, err := os.ReadFile(kept); err != nil || string(b) != "before\n" {
			t.Errorf("%s: the 0600 log after install holds %q, %v; want it as it was", goos, b, err)
		}

		refused := map[string]string{}
		for _, perm := range []fs.FileMode{0o640, 0o604, 0o620, 0o602, 0o610, 0o601} {
			p := filepath.Join(logs, goos+"-"+perm.String()+".log")
			if err := os.WriteFile(p, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(p, perm); err != nil {
				t.Fatal(err)
			}
			refused["a log of "+perm.String()] = p
		}
		folder := filepath.Join(logs, goos+"-folder")
		if err := os.Mkdir(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		refused["a folder"] = folder
		link := filepath.Join(logs, goos+"-link.log")
		if err := os.Symlink(kept, link); err != nil {
			t.Fatal(err)
		}
		refused["a symbolic link to a 0600 log"] = link
		fifo := filepath.Join(logs, goos+"-fifo.log")
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatal(err)
		}
		refused["a FIFO"] = fifo
		for what, log := range refused {
			p, fake, err := install1(log)
			if !errors.Is(err, ErrUsage) {
				t.Errorf("%s, %s: %v, want ErrUsage", goos, what, err)
			}
			if _, serr := os.Lstat(p.Files[0].Path); !errors.Is(serr, fs.ErrNotExist) || len(fake.ran) != 0 {
				t.Errorf("%s, %s: the unit file is %v and the tool ran %q, want neither", goos, what, serr, fake.ran)
			}
		}
		if len(refused) != 9 {
			t.Fatalf("%s: %d refusals", goos, len(refused))
		}
	}
}
