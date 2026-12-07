//go:build unix

package service

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// shortDir is a new folder for the test, removed after it, in the system temp folder itself: a
// test's own temp folder holds its name, and with it a socket path can pass the 103 bytes a socket
// address holds on macOS.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "sock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	return dir
}

// TestInstallRefusesASocketPathWhereSomethingElseIs: a rendered plan carries its socket's path as
// Plan.Socket, and an address none; Install of a plan whose socket path holds a regular file or a
// folder is refused with ErrUsage before anything is written or run, and what is there is left as it
// was, while a path with nothing at it is installed; on Linux and macOS a Plan.Socket that is not an
// absolute path in its clean form is refused with ErrUsage, and on Windows any is.
//
// What it costs when this fails: a Sockets path that names a file the caller keeps loses it, as the
// system removes what is at the path to bind there, as root for a System plan.
func TestInstallRefusesASocketPathWhereSomethingElseIs(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"linux", "darwin"} {
		dir := t.TempDir()
		at := filepath.Join(shortDir(t), "app.sock")
		name := map[string]string{"linux": "app", "darwin": "com.example.app"}[goos]
		p, err := render(hostOf(goos, dir), Description{Name: name, Argv: []string{"/usr/bin/app"}, Sockets: []string{at}})
		if err != nil || p.Socket != at {
			t.Fatalf("%s: the plan's socket is %q (%v), want %q", goos, p.Socket, err, at)
		}
		if a, err := render(hostOf(goos, dir), Description{Name: name, Argv: []string{"/usr/bin/app"}, Sockets: []string{"127.0.0.1:8080"}}); err != nil || a.Socket != "" {
			t.Errorf("%s: a plan with an address has the socket path %q (%v), want none", goos, a.Socket, err)
		}
		for what, plant := range map[string]func() error{
			"a regular file": func() error { return os.WriteFile(at, []byte("kept"), 0o600) },
			"a folder":       func() error { return os.Mkdir(at, 0o700) },
		} {
			if err := plant(); err != nil {
				t.Fatal(err)
			}
			sys := &system{goos: goos}
			if err := install(t.Context(), hostOf(goos, dir), p, sys.run); !errors.Is(err, ErrUsage) || len(sys.ran) != 0 {
				t.Errorf("%s, %s at the socket's path: %v and ran %q, want ErrUsage and nothing run", goos, what, err, sys.ran)
			}
			for _, f := range p.Files {
				if _, err := os.Lstat(f.Path); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("%s, %s at the socket's path: %s was written", goos, what, f.Path)
				}
			}
			if _, err := os.Lstat(at); err != nil {
				t.Errorf("%s, %s at the socket's path is gone: %v", goos, what, err)
			}
			if err := os.RemoveAll(at); err != nil {
				t.Fatal(err)
			}
		}
		sys := &system{goos: goos}
		for _, f := range p.Files {
			sys.files = append(sys.files, f.Path)
		}
		if err := install(t.Context(), hostOf(goos, dir), p, sys.run); err != nil {
			t.Errorf("%s, nothing at the socket's path: %v", goos, err)
		}
		for _, bad := range []string{"run/app.sock", "/run/../app.sock"} {
			q := p
			q.Socket = bad
			if err := install(t.Context(), hostOf(goos, t.TempDir()), q, (&system{goos: goos}).run); !errors.Is(err, ErrUsage) {
				t.Errorf("%s, the plan's socket %q: %v, want ErrUsage", goos, bad, err)
			}
		}
	}
	w := plans(t.TempDir())["windows"]
	w.Socket = `C:\app.sock`
	if err := install(t.Context(), hostOf("windows"), w, (&system{goos: "windows"}).run); !errors.Is(err, ErrUsage) {
		t.Errorf("windows, a plan with a socket: %v, want ErrUsage", err)
	}
}
