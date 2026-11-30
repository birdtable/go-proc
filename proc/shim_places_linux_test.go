package proc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: a row names file system types by their numbers
)

// placedLink is the mount seam of these rows: a planted proc link whose text is /m/<id>/dir or
// /m/<id>/file stands for a folder or a file on the mount of that id, as heldMounts lists them (24
// sysfs, 35 the caller's cgroup v2, 90 the cover's tmpfs, 91 the cover) or as none does (120);
// /m/eacces/... cannot be placed; and any other link, a socket's or a pipe's, a folder on mount 999,
// which no mountinfo lists, so a row shows that fdsOf never asks of one. A link not planted is gone.
func placedLink(path string) (string, bool, error) {
	link, err := os.Readlink(path)
	if err != nil {
		return "", false, err
	}
	rest, ok := strings.CutPrefix(link, "/m/")
	if !ok {
		return "999", true, nil
	}
	id, kind, _ := strings.Cut(rest, "/")
	if id == "eacces" {
		return "", false, syscall.EACCES
	}
	return id, kind == "dir", nil
}

// placesRun is a tookRun whose one thread, 7, holds the shim's covers (heldMounts), has the status
// the shim leaves, its cwd and root at the links given ("" for none), and a descriptor at each of
// fds, numbered from 0, with the mount seam placedLink, and every descriptor's file system sysfs.
func placesRun(t *testing.T, cwd, root string, fds ...string) *runCgroup {
	t.Helper()
	run := tookRun(t)
	tookTree(t, run.proc, "7", tookStatus("1", "0000000000000000"))
	for _, f := range []string{"cgroup.threads", "cgroup.procs"} {
		if err := os.WriteFile(filepath.Join(run.path, f), []byte("7\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, link := range map[string]string{"cwd": cwd, "root": root} {
		if link == "" {
			continue
		}
		if err := os.Symlink(link, filepath.Join(run.proc, "7", name)); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(run.proc, "7", "fd")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for n, link := range fds {
		if err := os.Symlink(link, filepath.Join(dir, strconv.Itoa(n))); err != nil {
			t.Fatal(err)
		}
	}
	run.mount = placedLink
	run.magic = func(string) (int64, error) { return unix.SYSFS_MAGIC, nil }
	return run
}

// TestShimTookRefusesAFolderOffTheThreadsMountsOrOnTheCallersCgroupMount: shimTook, of a thread that
// holds the shim's covers, the status the shim leaves and no descriptor on a cgroup file system,
// refuses, as ErrRefused and errShimForged, one whose working folder (cwd) or root is on the
// caller's cgroup mount under the cover, a mount its mountinfo lists that is a cgroup mount and not
// the cover; one whose cwd, or a descriptor of a folder, is on a mount none of its mountinfo lists,
// as a detached clone open_tree made of /sys, which holds the caller's cgroup mount below it, is;
// and one whose cwd, root or folder cannot be placed, the kernel's statx giving no mount id before
// Linux 5.8 among them. It passes a cwd and a root on a mount the mountinfo lists, the cover among
// them, a file on a mount none lists, which reaches no mount past its own, and a thread with no cwd
// or root, one that is gone. Planted proc links and a mount seam (placedLink) stand for the thread,
// as no row starts a program that skips the shim.
//
// What it costs when this fails: a program that skipped the shim, dropped its capabilities, set
// no_new_privs, covered its mounts as the shim does and wrote the ready byte keeps the caller's
// cgroup mount by its folder, its root or a detached clone, from which it can freeze or kill the
// caller's cgroups or lift its own limit, and the caller takes the run as held; or a run the shim
// set up is refused.
func TestShimTookRefusesAFolderOffTheThreadsMountsOrOnTheCallersCgroupMount(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, cwd, root string
		fds             []string
		bad             string // "" for a pass, else what the refusal says
	}{
		{name: "a cwd and a root on mounts its mountinfo lists", cwd: "/m/24/dir", root: "/m/24/dir"},
		{name: "a cwd on the shim's cover", cwd: "/m/91/dir", root: "/m/24/dir"},
		{name: "a cwd on the cover's tmpfs", cwd: "/m/90/dir", root: "/m/24/dir"},
		{name: "a thread that is gone, with no cwd or root", fds: []string{"/m/24/dir"}},
		{name: "a file on a mount no mountinfo lists", cwd: "/m/24/dir", root: "/m/24/dir", fds: []string{"/m/120/file"}},
		{name: "a folder on a mount its mountinfo lists", cwd: "/m/24/dir", root: "/m/24/dir", fds: []string{"/m/24/dir"}},
		{name: "a cwd on the caller's cgroup mount under the cover", cwd: "/m/35/dir", root: "/m/24/dir",
			bad: "thread 7 has its cwd on cgroup mount 35, which is not the shim's cover"},
		{name: "a root on the caller's cgroup mount under the cover", cwd: "/m/24/dir", root: "/m/35/dir",
			bad: "thread 7 has its root on cgroup mount 35, which is not the shim's cover"},
		{name: "a cwd on a detached clone of a mount above the cgroup one", cwd: "/m/120/dir", root: "/m/24/dir",
			bad: "thread 7 has its cwd on mount 120, which none of its mountinfo lists"},
		{name: "a root on a detached clone of a mount above the cgroup one", cwd: "/m/24/dir", root: "/m/120/dir",
			bad: "thread 7 has its root on mount 120, which none of its mountinfo lists"},
		{name: "a descriptor of a folder on a detached clone of a mount above the cgroup one", cwd: "/m/24/dir", root: "/m/24/dir", fds: []string{"/m/24/dir", "/m/120/dir"},
			bad: "thread 7 holds descriptor 1, a folder, on mount 120, which none of its mountinfo lists"},
		{name: "a cwd that cannot be placed", cwd: "/m/eacces/dir", root: "/m/24/dir",
			bad: "thread 7 has a cwd that could not be placed: permission denied"},
		{name: "a descriptor that cannot be placed", cwd: "/m/24/dir", root: "/m/24/dir", fds: []string{"/m/eacces/dir"},
			bad: "thread 7 descriptor 0 could not be placed: permission denied"},
	} {
		err := placesRun(t, c.cwd, c.root, c.fds...).shimTook()
		switch {
		case c.bad == "" && err != nil:
			t.Errorf("%s: %v, want nil", c.name, err)
		case c.bad != "" && (!errors.Is(err, ErrRefused) || !errors.Is(err, errShimForged) || !strings.Contains(fmt.Sprint(err), c.bad)):
			t.Errorf("%s: %v, want a refusal that is errShimForged and says %q", c.name, err, c.bad)
		}
	}
	run := placesRun(t, "/m/24/dir", "/m/24/dir")
	run.mount = func(string) (string, bool, error) { return "", false, errNoMountID }
	if err := run.shimTook(); !errors.Is(err, errShimForged) || !strings.Contains(fmt.Sprint(err), "Linux 5.8") {
		t.Errorf("a kernel whose statx gives no mount id: %v, want a refusal that is errShimForged and names Linux 5.8", err)
	}
}

// TestShimTookJudgesNoDescriptorThatIsNoFolderByItsMount: shimTook passes a thread whose descriptors
// are a socket, a pipe, an anonymous inode, a pidfd and namespaces other than a mount one, though the
// mount seam would place each on a folder of a mount no mountinfo lists: fdsOf judges a descriptor's
// mount only where its link is a path.
//
// What it costs when this fails: a healthy run, whose second stage holds pipes and whose runtime
// holds an epoll and a pidfd, is refused as forged.
func TestShimTookJudgesNoDescriptorThatIsNoFolderByItsMount(t *testing.T) {
	t.Parallel()
	run := placesRun(t, "/m/24/dir", "/m/24/dir", "socket:[11]", "pipe:[12]", "anon_inode:[eventpoll]", "anon_inode:[pidfd]", "pidfd:[13]", "user:[4026531837]", "net:[4026531840]")
	if err := run.shimTook(); err != nil {
		t.Errorf("a socket, a pipe, an anonymous inode, a pidfd and namespaces: %v, want nil", err)
	}
}

// TestShimTookDoesNotSeeADescriptorInFlight is the record of a gap, not a guard: shimTook passes a
// thread that holds both ends of a socket pair, as a program that skipped the shim does that keeps a
// descriptor on the caller's cgroup mount in flight in it, sent and not yet received, where no read
// of the thread's finds it. limits.go and the README's bounds name it. The row fails when the check
// starts to refuse such a thread: the gap has closed then, and limits.go, the README and this row
// change with it.
func TestShimTookDoesNotSeeADescriptorInFlight(t *testing.T) {
	t.Parallel()
	run := placesRun(t, "/m/24/dir", "/m/24/dir", "socket:[21]", "socket:[22]")
	if err := run.shimTook(); err != nil {
		t.Errorf("a thread that holds both ends of a socket pair: %v; the gap limits.go names has closed, so limits.go, the README's bounds and this row change", err)
	}
}
