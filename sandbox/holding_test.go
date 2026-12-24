package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// realTemp is a new folder of the test's by its real path, with no symbolic
// link in it, and in it the folders names, made.
func realTemp(t *testing.T, names ...string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.MkdirAll(filepath.Join(dir, n), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestRunHoldingTakesItsFoldersByTheirRealPathsOnly: a folder that is not an
// absolute path, does not exist or is a file, one named twice in a list,
// across the lists or through a symbolic link, a read-only folder beneath or
// equal to a read-write one, and no folder at all are each ErrUsage before
// anything is set, and none of them matches ErrNoBlock. The folders that
// pass come back by their real paths, in their lists, in their order; a
// read-write folder beneath a read-only one is a narrower grant and passes.
//
// What it costs when this fails: a folder the caller did not mean is granted, a symbolic link moves a
// grant after the check, a read-only folder can be written, or RunHolding with no folder runs with
// every file open while the caller believes them held.
func TestRunHoldingTakesItsFoldersByTheirRealPathsOnly(t *testing.T) {
	t.Parallel()
	dir := realTemp(t, "rw", "ro", "ro2", "rw/inner", "ro/inner")
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Windows makes a symbolic link only for an account with the privilege to,
	// so there the rows that name one are run only where the link was made.
	linked := true
	if err := os.Symlink(filepath.Join(dir, "rw"), filepath.Join(dir, "link")); err != nil {
		if runtime.GOOS != "windows" { //nolint:forbidigo // arch.ports.1: Windows makes a symbolic link only for an account with the privilege, so only there may the link be missing
			t.Fatal(err)
		}
		linked = false
		t.Logf("no symbolic link here, so the rows that name one are left out: %v", err)
	}
	at := func(n string) string { return filepath.Join(dir, n) }
	// root is the root folder of dir's volume, and the program an absolute
	// path on every system, "/" and a file under dir on Unix, a drive's root
	// and a file under dir on Windows.
	root := filepath.VolumeName(dir) + string(filepath.Separator)
	prog := at("program")
	// checked is RunHolding's own order: the program, then the folders.
	checked := func(f Folders, path string) (named, error) {
		if _, err := usage(path, []string{"lint"}); err != nil {
			return named{}, err
		}
		return holding(f)
	}
	bad := []struct {
		claim   string
		folders Folders
		path    string
		says    string
	}{
		{"a relative folder", Folders{ReadWrite: []string{"rw"}}, prog, "not an absolute path"},
		{"a relative read-only folder", Folders{ReadWrite: []string{at("rw")}, ReadOnly: []string{"./ro"}}, prog, "not an absolute path"},
		{"a folder that does not exist", Folders{ReadWrite: []string{at("gone")}}, prog, "cannot be held"},
		{"a read-only folder that does not exist", Folders{ReadOnly: []string{at("gone")}}, prog, "cannot be held"},
		{"a file", Folders{ReadOnly: []string{at("file")}}, prog, "it is not a folder"},
		{"a folder named twice", Folders{ReadWrite: []string{at("rw"), at("rw")}}, prog, "named twice"},
		{"a folder named twice with a trailing slash", Folders{ReadOnly: []string{at("ro"), at("ro") + "/"}}, prog, "named twice"},
		{"a folder in both lists", Folders{ReadWrite: []string{at("rw")}, ReadOnly: []string{at("rw")}}, prog, "named twice"},
		{"a folder named again through a link", Folders{ReadWrite: []string{at("rw")}, ReadOnly: []string{at("link")}}, prog, "named twice"},
		{"a read-only folder beneath a read-write one", Folders{ReadWrite: []string{at("rw")}, ReadOnly: []string{at("rw/inner")}}, prog, "beneath the read-write folder"},
		{"a read-only folder beneath a read-write root", Folders{ReadWrite: []string{root}, ReadOnly: []string{at("ro")}}, prog, "beneath the read-write folder"},
		{"no folder", Folders{}, prog, "names no folder"},
		{"empty lists", Folders{ReadWrite: []string{}, ReadOnly: []string{}}, prog, "names no folder"},
		{"a program not by its absolute path", Folders{ReadWrite: []string{at("rw")}}, "make", `the program "make" is not named by its absolute path`},
	}
	ran := 0
	for _, r := range bad {
		if !linked && strings.Contains(r.claim, "link") {
			continue
		}
		ran++
		n, err := checked(r.folders, r.path)
		if !errors.Is(err, ErrUsage) || !strings.Contains(err.Error(), r.says) {
			t.Errorf("%s: %v; want ErrUsage, saying %q", r.claim, err, r.says)
		}
		if errors.Is(err, ErrNoBlock) {
			t.Errorf("%s: %v matches ErrNoBlock, but nothing was set", r.claim, err)
		}
		if n.holds() {
			t.Errorf("%s: folders came back with the error: %+v", r.claim, n)
		}
	}
	if ran < len(bad)-1 {
		t.Fatalf("ran %d of the %d rows", ran, len(bad))
	}
	good := []struct {
		claim   string
		folders Folders
		want    named
	}{
		{"read-write alone", Folders{ReadWrite: []string{at("rw")}}, named{readWrite: []string{at("rw")}}},
		{"read-only alone", Folders{ReadOnly: []string{at("ro"), at("ro2")}}, named{readOnly: []string{at("ro"), at("ro2")}}},
		{"a link, by its real path", Folders{ReadWrite: []string{at("link")}, ReadOnly: []string{at("ro")}}, named{readWrite: []string{at("rw")}, readOnly: []string{at("ro")}}},
		{"a read-write folder beneath a read-only one", Folders{ReadWrite: []string{at("ro/inner")}, ReadOnly: []string{at("ro")}}, named{readWrite: []string{at("ro/inner")}, readOnly: []string{at("ro")}}},
		{"a name with dots", Folders{ReadWrite: []string{at("ro") + "/../rw/."}}, named{readWrite: []string{at("rw")}}},
		{"the root, read-only", Folders{ReadWrite: []string{at("rw")}, ReadOnly: []string{root}}, named{readWrite: []string{at("rw")}, readOnly: []string{root}}},
	}
	ran = 0
	for _, r := range good {
		if !linked && strings.Contains(r.claim, "link") {
			continue
		}
		ran++
		n, err := checked(r.folders, prog)
		if err != nil || !slices.Equal(n.readWrite, r.want.readWrite) || !slices.Equal(n.readOnly, r.want.readOnly) {
			t.Errorf("%s: %+v, %v; want %+v", r.claim, n, err, r.want)
		}
	}
	if ran < len(good)-1 {
		t.Fatalf("ran %d of the %d rows", ran, len(good))
	}
}

// TestTheFileRightsAreThoseOfTheKernelsUapi: the rights the ruleset handles
// and grants are the kernel's numbers: every right of ABI 6 is bits 0 to
// 15, reading and running are EXECUTE, READ_FILE and READ_DIR, the null
// device's are WRITE_FILE and READ_FILE, and RESOLVE_UNIX, bit 16, is in none
// of them, so no rule grants a Unix socket made outside.
//
// What it costs when this fails: a right is handled that the kernel does not know, and the ruleset is
// refused, or a right is left unhandled and open everywhere, or a read-only folder can be written.
func TestTheFileRightsAreThoseOfTheKernelsUapi(t *testing.T) {
	t.Parallel()
	if landlockAccessFSABI6 != 0xffff {
		t.Errorf("every right of ABI 6 is %#x, want 0xffff", landlockAccessFSABI6)
	}
	if landlockAccessFSRead != 0x1|0x4|0x8 {
		t.Errorf("reading and running is %#x, want EXECUTE, READ_FILE and READ_DIR, 0xd", landlockAccessFSRead)
	}
	if landlockAccessFSNull != 0x2|0x4 {
		t.Errorf("the null device's rights are %#x, want WRITE_FILE and READ_FILE, 0x6", landlockAccessFSNull)
	}
	if landlockAccessFSResolveUnix&(landlockAccessFSABI6|landlockAccessFSRead) != 0 {
		t.Errorf("RESOLVE_UNIX %#x is among the rights a folder grants", landlockAccessFSResolveUnix)
	}
	n := named{readWrite: []string{"/w1", "/w2"}, readOnly: []string{"/r"}}
	want := []pathRule{{"/w1", 0xffff}, {"/w2", 0xffff}, {"/r", 0xd}, {"/dev/null", 0x6}}
	if got := n.rules(); !slices.Equal(got, want) {
		t.Errorf("the rules are %+v, want %+v", got, want)
	}
	if got := (named{}).rules(); got != nil {
		t.Errorf("no folder gives the rules %+v, want none", got)
	}
}

// TestTheLinuxBlockHoldingFilesGrantsThemBeneathTheFoldersAlone: with
// folders, the ruleset handles every file right of ABI 6, with RESOLVE_UNIX
// from ABI 9, and grants them beneath the folders and on the null device
// alone: every right beneath a read-write folder, reading and running
// beneath a read-only one, and reading and writing the null device. The
// probe's file is read and written before the ruleset and refused behind it,
// the steps are those of the block that leaves the files open,
// with /proc/self/fd and the null device asked for after Landlock and the
// probe's folder removed before the control, and the program is run.
//
// What it costs when this fails: the ruleset handles no file right and every file stays open, or a
// folder is granted more than its list says, and the program reads or writes outside them.
func TestTheLinuxBlockHoldingFilesGrantsThemBeneathTheFoldersAlone(t *testing.T) {
	t.Parallel()
	n := named{readWrite: []string{"/work"}, readOnly: []string{"/usr/bin", "/lib"}}
	rules := []pathRule{{"/work", landlockAccessFSABI6}, {"/usr/bin", landlockAccessFSRead}, {"/lib", landlockAccessFSRead}, {"/dev/null", landlockAccessFSNull}}
	rows := []struct {
		arch      string
		abi       int
		handledFS uint64
	}{
		{"amd64", 6, landlockAccessFSABI6},
		{"arm64", 8, landlockAccessFSABI6},
		{"amd64", 9, landlockAccessFSABI6 | landlockAccessFSResolveUnix},
		{"arm64", 11, landlockAccessFSABI6 | landlockAccessFSResolveUnix},
	}
	for _, r := range rows {
		k := &fakeKernel{abi: r.abi, failWith: errors.New("unused"), fail: "exec"}
		err := linuxHolding(k, r.arch, n)
		if want := []string{"noNewPrivs", "closeAtExec", "stdioFamilies", "landlockABI", "procFDs", "nullDevice", "holdOutside", "unlink", "reach", "restrict", "loadFilter", "reach", "release", "exec"}; !slices.Equal(k.calls, want) {
			t.Errorf("%s ABI %d: the steps were %q, want %q", r.arch, r.abi, k.calls, want)
		}
		if k.handledFS != r.handledFS || !slices.Equal(k.rules, rules) {
			t.Errorf("%s ABI %d: the ruleset handled %#x and granted %+v, want %#x and %+v", r.arch, r.abi, k.handledFS, k.rules, r.handledFS, rules)
		}
		if want := []held{unlinkedHeld(), unlinkedHeld()}; !slices.Equal(k.probed, want) || k.released != unlinkedHeld() {
			t.Errorf("%s ABI %d: reached %+v and released %+v, want the probe unlinked, reached twice and released once", r.arch, r.abi, k.probed, k.released)
		}
		if want := append([]string{member()[0]}, member()...); !slices.Equal(k.ran, want) {
			t.Errorf("%s ABI %d: the program run was %q, want %q", r.arch, r.abi, k.ran, want)
		}
		if err == nil || errors.Is(err, ErrNoBlock) || !strings.Contains(err.Error(), "could not be started behind the block") {
			t.Errorf("%s ABI %d: an exec that returned: %v; want it failed, behind a block that was set", r.arch, r.abi, err)
		}
	}
	if len(rows) == 0 {
		t.Fatal("no rows ran")
	}
}

// TestARunWithFoldersAndNoProcIsRefused: with folders and no /proc/self/fd, the run is refused by that
// name, matching ErrNoBlock, with no probe made, no ruleset set and no program run. Without folders it
// is not asked for, and the program is run.
//
// What it costs when this fails: RunHolding runs a program on a system Check refuses, and which its
// docs say it refuses.
func TestARunWithFoldersAndNoProcIsRefused(t *testing.T) {
	t.Parallel()
	k := &fakeKernel{abi: 6, fail: "procFDs", failWith: syscall.ENOENT}
	err := linuxHolding(k, "amd64", named{readWrite: []string{"/work"}})
	if want := "the landlock ruleset could not be set: /proc/self/fd is not there, and RunHolding runs no program without /proc mounted: "; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("with folders and no /proc/self/fd: %v; want it refused, saying %q", err, want)
	}
	refusedAsNoBlock(t, "with folders and no /proc/self/fd", err, syscall.ENOENT)
	if want := []string{"noNewPrivs", "closeAtExec", "stdioFamilies", "landlockABI", "procFDs"}; !slices.Equal(k.calls, want) {
		t.Errorf("the steps were %q, want %q, then none", k.calls, want)
	}
	open := &fakeKernel{abi: 6, fail: "procFDs", failWith: syscall.ENOENT}
	if err := linuxBlock(open, "amd64"); errors.Is(err, ErrNoBlock) || open.ran == nil || slices.Contains(open.calls, "procFDs") {
		t.Errorf("without folders /proc/self/fd decided the run: %v, after the steps %q", err, open.calls)
	}
}

// TestARunWithFoldersAndNoNullDeviceIsRefused: with folders and no null device, or something else in
// its place, the run is refused naming /dev/null, matching ErrNoBlock, on Linux with no probe made and no
// ruleset set, on macOS with no stream marked and no dry run, and with no program run. Without folders it
// is not asked for, and the program is run.
//
// What it costs when this fails: RunHolding runs a program that cannot throw its output away on a
// system Check refuses, or refuses it with an error that does not say what is missing.
func TestARunWithFoldersAndNoNullDeviceIsRefused(t *testing.T) {
	t.Parallel()
	k := &fakeKernel{abi: 6, fail: "nullDevice", failWith: syscall.ENOENT}
	err := linuxHolding(k, "amd64", named{readWrite: []string{"/work"}})
	if want := "the landlock ruleset could not be set: /dev/null cannot be granted, and RunHolding runs no program without the null device: "; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("with folders and no null device: %v; want it refused, saying %q", err, want)
	}
	refusedAsNoBlock(t, "with folders and no null device", err, syscall.ENOENT)
	if want := []string{"noNewPrivs", "closeAtExec", "stdioFamilies", "landlockABI", "procFDs", "nullDevice"}; !slices.Equal(k.calls, want) {
		t.Errorf("the steps were %q, want %q, then none", k.calls, want)
	}
	open := &fakeKernel{abi: 6, fail: "nullDevice", failWith: syscall.ENOENT}
	if err := linuxBlock(open, "amd64"); errors.Is(err, ErrNoBlock) || open.ran == nil || slices.Contains(open.calls, "nullDevice") {
		t.Errorf("without folders the null device decided the run: %v, after the steps %q", err, open.calls)
	}

	k = &fakeKernel{fail: "nullDevice", failWith: syscall.ENOENT}
	err = macHolding(k, named{readWrite: []string{"/work"}})
	if want := "/dev/null cannot be granted, and RunHolding runs no program without the null device: "; err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("on macOS, with folders and no null device: %v; want it refused, saying %q", err, want)
	}
	refusedAsNoBlock(t, "on macOS, with folders and no null device", err, syscall.ENOENT)
	if !slices.Equal(k.calls, []string{"nullDevice"}) || k.dried != nil || k.ran != nil {
		t.Errorf("on macOS: the steps were %q, the dry run %q and the exec %q; want the one ask and nothing after it", k.calls, k.dried, k.ran)
	}
	open = &fakeKernel{fail: "nullDevice", failWith: syscall.ENOENT}
	if err := macBlock(open); open.ran == nil || slices.Contains(open.calls, "nullDevice") {
		t.Errorf("on macOS, without folders, the null device decided the run: %v, after the steps %q", err, open.calls)
	}
}

// TestEachFileStepOfTheLinuxBlockThatFailsRefusesTheRun: holding files, a
// probe file that cannot be read or written before the ruleset, one read or
// written behind it, one refused with another error than Landlock's EACCES,
// which the host may give, a probe folder beneath or equal to a folder the
// block grants, one that can't be removed with its files held open, and a ruleset whose rules are refused each refuse the run,
// matching ErrNoBlock, with the probe released and no program run. Without
// folders, the same file answering behind the block is not the block's to
// refuse, and the program runs.
//
// What it costs when this fails: a block that does not hold the files runs the program anyway, and it
// reads and writes outside the folders while its caller believes them held.
func TestEachFileStepOfTheLinuxBlockThatFailsRefusesTheRun(t *testing.T) {
	t.Parallel()
	// The folders and the probe's are Linux paths, slash paths on every host,
	// as linuxHolding runs the Linux block's logic on a fake kernel: Windows
	// volume paths are never handed to it, and probeOutside compares by "/".
	work, usr := "/work", "/usr"
	inWork, inUsr := "/work/tmp/netblock-1", "/usr/tmp/netblock-1"
	q := strconv.Quote
	n := named{readWrite: []string{work}, readOnly: []string{usr}}
	rows := []struct {
		claim string
		k     *fakeKernel
		arch  string
		says  string
		last  string
	}{
		{"the control's read does not go through", &fakeKernel{abi: 6, before: &reached{read: syscall.EACCES}}, "amd64", "would not be the block's: the read, " + syscall.EACCES.Error() + ", and the write, it went through", "release"},
		{"the control's write does not go through", &fakeKernel{abi: 9, before: &reached{write: syscall.EROFS}}, "arm64", "file could not be read and written before the block was set", "release"},
		{"the file is read behind the block", &fakeKernel{abi: 9, after: &reached{stream: syscall.EACCES, dgram: syscall.EACCES, inet: syscall.EPERM, read: nil, write: syscall.EACCES}}, "amd64", "does not hold the files: the probe's read of its file", "release"},
		{"the file is written behind the block", &fakeKernel{abi: 6, after: &reached{stream: syscall.EPERM, dgram: syscall.EPERM, inet: syscall.EPERM, read: syscall.EACCES, write: nil}}, "arm64", "does not hold the files: the probe's write of its file", "release"},
		{"the file is neither refused", &fakeKernel{abi: 6, after: &reached{stream: syscall.EPERM, dgram: syscall.EPERM, inet: syscall.EPERM}}, "amd64", "does not hold the files", "release"},
		{"the read refused with EPERM, which is not Landlock's", &fakeKernel{abi: 9, after: &reached{stream: syscall.EACCES, dgram: syscall.EACCES, inet: syscall.EPERM, read: syscall.EPERM, write: syscall.EACCES}}, "amd64", "read of its file was refused with " + syscall.EPERM.Error() + ", but the block's refusal is " + syscall.EACCES.Error(), "release"},
		{"the write refused with EROFS, which the host gives", &fakeKernel{abi: 6, after: &reached{stream: syscall.EPERM, dgram: syscall.EPERM, inet: syscall.EPERM, read: syscall.EACCES, write: syscall.EROFS}}, "arm64", "write of its file was refused with " + syscall.EROFS.Error(), "release"},
		{"the probe's folder beneath a read-write folder", &fakeKernel{abi: 9, dir: inWork}, "amd64", "in TMPDIR: " + q(inWork) + " is beneath " + q(work), "release"},
		{"the probe's folder beneath a read-only folder", &fakeKernel{abi: 6, dir: inUsr}, "arm64", "is beneath " + q(usr), "release"},
		{"the probe's folder is a folder granted", &fakeKernel{abi: 6, dir: work}, "amd64", q(work) + " is beneath " + q(work), "release"},
		{"the probe's folder stays, its files held open", &fakeKernel{abi: 6, fail: "unlink", failWith: syscall.ENOTEMPTY}, "amd64", "as on NFS. Name a folder on another file system in Folders.Probe, or in TMPDIR: " + syscall.ENOTEMPTY.Error(), "release"},
		{"the probe's folder is not removed, as a name in it is not opened", &fakeKernel{abi: 6, fail: "unlink", failWith: fmt.Errorf("%w: %w", errProbeNames, syscall.EMFILE)}, "amd64", errProbeNames.Error() + ": " + syscall.EMFILE.Error(), "release"},
		{"the rules are refused", &fakeKernel{abi: 6, fail: "restrict", failWith: syscall.EBADF}, "amd64", "landlock ruleset could not be set: " + syscall.EBADF.Error(), "release"},
	}
	for _, r := range rows {
		err := linuxHolding(r.k, r.arch, n)
		if err == nil || !strings.Contains(err.Error(), r.says) || !strings.Contains(err.Error(), "the program is not run") {
			t.Errorf("%s: %v; want it refused, saying %q", r.claim, err, r.says)
		}
		if r.k.ran != nil || slices.Contains(r.k.calls, "exec") {
			t.Errorf("%s: the program was run: %q", r.claim, r.k.ran)
		}
		refusedAsNoBlock(t, r.claim, err, r.k.failWith)
		if last := lastOf(r.k.calls); last != r.last || r.k.released.stream != fakeHeld().stream {
			t.Errorf("%s: the last step taken was %q and %+v released, want %q, the probe released, then none", r.claim, last, r.k.released, r.last)
		}
		// Another file system is the advice only where the folder itself could not be removed.
		if stays := errors.Is(r.k.failWith, syscall.ENOTEMPTY); err != nil && strings.Contains(err.Error(), "as on NFS") != stays {
			t.Errorf("%s: %v; want NFS named: %t", r.claim, err, stays)
		}
		// A probe folder in a granted folder is refused before the ruleset.
		if strings.Contains(r.claim, "probe's folder") && slices.Contains(r.k.calls, "restrict") {
			t.Errorf("%s: the ruleset was set over a probe it could not refuse", r.claim)
		}
	}
	if len(rows) == 0 {
		t.Fatal("no rows ran")
	}
	open := &fakeKernel{abi: 9, dir: inWork, before: &reached{read: syscall.EACCES}, after: &reached{stream: syscall.EACCES, dgram: syscall.EACCES, inet: syscall.EPERM}, fail: "exec", failWith: errors.New("unused")}
	if err := linuxBlock(open, "amd64"); errors.Is(err, ErrNoBlock) || open.ran == nil {
		t.Errorf("without folders, the probe's file decided the run: %v", err)
	}
}

// TestTheMacBlockHoldingFilesPassesEachFolderAsAParameter: with folders, the
// profile denies every file read and write, gives back the root folder's own
// list, and grants reading beneath each read-only folder and reading and
// writing beneath each read-write one, each by a (param ...) the sandbox's
// -D sets, and then reading, writing and the metadata of the null device,
// by its literal name, and no other right on it; it denies every exec and gives back the exec of a file beneath
// any folder, by the same parameters, and of the dry run's /usr/bin/true;
// the network, ioctl and mach-lookup clauses are kept whole. It gives back
// the metadata alone of each folder above a folder, by its literal name and
// a parameter, once, from the root down, and of none that is a folder or
// beneath one; with nothing above, it has no such clause at all. After the
// grants it denies every mount and unmount, and then removing, moving and
// making each read-write folder
// itself, by its literal name and the grant's own parameter; and, where one
// is beneath another, each folder between them and each one's name on the
// disk where the caller spelled it otherwise. A read-write folder beneath a
// read-only one adds no further name, and with no read-write folder there
// is no such clause. Without folders the profile is the one that leaves the
// files open, with no parameter.
//
// What it costs when this fails: the profile leaves the files open, grants a folder more than its list,
// carries a folder's name in its text, where a name could change what it allows, lets a program
// behind the block start a program outside the folders, grants a read-write folder itself with what is
// beneath it, gives the metadata of a folder that is not
// above one, or of every file, or refuses the null device, or grants its mode, its owner or its removal.
func TestTheMacBlockHoldingFilesPassesEachFolderAsAParameter(t *testing.T) {
	t.Parallel()
	head := `(version 1)(allow default)(deny network*)(deny file-read* file-write*)(allow file-read-data (literal "/"))`
	// mounts comes after every grant, the last of which is the null device.
	mounts := `(allow file-read-data file-read-metadata file-write-data (literal "/dev/null"))(deny file-mount)(deny file-unmount)(deny file-write-mount)(deny file-write-umount)`
	root := `(allow file-read-metadata (literal (param "AN0")))`
	exec := `(deny process-exec*)(allow process-exec* (literal "/usr/bin/true")`
	tail := `(deny file-ioctl (ioctl-command #x80017472))(deny mach-lookup)(allow mach-lookup (global-name "com.apple.system.opendirectoryd.libinfo"))(deny mach-priv-task-port)(deny signal)(allow signal (target same-sandbox))`
	// place is the clause that holds the folders themselves in place, by their parameters.
	place := func(params ...string) string {
		c := `(deny file-write-unlink file-write-create`
		for _, p := range params {
			c += ` (literal (param "` + p + `"))`
		}
		return c + ")"
	}
	rows := []struct {
		claim   string
		n       named
		profile string
		params  []string
		disk    map[string]string
	}{
		{"no folder", named{}, `(version 1)(allow default)(deny network*)` + tail, nil, nil},
		{"read-write and read-only", named{readWrite: []string{"/w1", "/w2"}, readOnly: []string{"/r"}},
			head + `(allow file-read* (subpath (param "RO0")))(allow file-read* file-write* (subpath (param "RW0")) (subpath (param "RW1")))` + mounts + place("RW0", "RW1") + root +
				exec + ` (subpath (param "RO0")) (subpath (param "RW0")) (subpath (param "RW1")))` + tail,
			[]string{"-D", "RO0=/r", "-D", "RW0=/w1", "-D", "RW1=/w2", "-D", "AN0=/"}, nil},
		{"read-write alone", named{readWrite: []string{"/w"}},
			head + `(allow file-read* file-write* (subpath (param "RW0")))` + mounts + place("RW0") + root + exec + ` (subpath (param "RW0")))` + tail,
			[]string{"-D", "RW0=/w", "-D", "AN0=/"}, nil},
		{"read-only alone", named{readOnly: []string{"/r1", "/r2"}},
			head + `(allow file-read* (subpath (param "RO0")) (subpath (param "RO1")))` + mounts + root + exec + ` (subpath (param "RO0")) (subpath (param "RO1")))` + tail,
			[]string{"-D", "RO0=/r1", "-D", "RO1=/r2", "-D", "AN0=/"}, nil},
		{"nested and shared ancestors", named{readWrite: []string{"/a/b/c", "/x/y/z"}, readOnly: []string{"/a"}},
			head + `(allow file-read* (subpath (param "RO0")))(allow file-read* file-write* (subpath (param "RW0")) (subpath (param "RW1")))` + mounts + place("RW0", "RW1") +
				`(allow file-read-metadata (literal (param "AN0")) (literal (param "AN1")) (literal (param "AN2")))` +
				exec + ` (subpath (param "RO0")) (subpath (param "RW0")) (subpath (param "RW1")))` + tail,
			[]string{"-D", "RO0=/a", "-D", "RW0=/a/b/c", "-D", "RW1=/x/y/z", "-D", "AN0=/", "-D", "AN1=/x", "-D", "AN2=/x/y"}, nil},
		{"a read-write folder beneath another, and the folder between them", named{readWrite: []string{"/w", "/w/x/y"}},
			head + `(allow file-read* file-write* (subpath (param "RW0")) (subpath (param "RW1")))` + mounts + place("RW0", "RW1", "HE0") + root +
				exec + ` (subpath (param "RW0")) (subpath (param "RW1")))` + tail,
			[]string{"-D", "RW0=/w", "-D", "RW1=/w/x/y", "-D", "HE0=/w/x", "-D", "AN0=/"}, nil},
		{"a read-write folder beneath another, spelled in other letters than the disk's", named{readWrite: []string{"/w", "/w/X/Y"}},
			head + `(allow file-read* file-write* (subpath (param "RW0")) (subpath (param "RW1")))` + mounts + place("RW0", "RW1", "HE0", "HE1") + root +
				exec + ` (subpath (param "RW0")) (subpath (param "RW1")))` + tail,
			[]string{"-D", "RW0=/w", "-D", "RW1=/w/X/Y", "-D", "HE0=/w/x", "-D", "HE1=/w/x/y", "-D", "AN0=/"}, map[string]string{"/w/X/Y": "/w/x/y"}},
		{"the root itself, with nothing above it", named{readOnly: []string{"/"}},
			head + `(allow file-read* (subpath (param "RO0")))` + mounts + exec + ` (subpath (param "RO0")))` + tail,
			[]string{"-D", "RO0=/"}, nil},
	}
	for _, r := range rows {
		k := &fakeKernel{fail: "exec", failWith: errors.New("unused"), names: r.disk}
		err := macHolding(k, r.n)
		want := append(append(append([]string{sandboxProgram, sandboxProgram}, r.params...), "-p", r.profile), member()...)
		if !slices.Equal(k.ran, want) {
			t.Errorf("%s: the sandbox ran %q, want %q", r.claim, k.ran, want)
		}
		dry := append(append(append([]string{sandboxProgram}, r.params...), "-p", r.profile), macNoop)
		if !slices.Equal(k.dried, dry) {
			t.Errorf("%s: the dry run was %q, want %q, the same profile and parameters as the exec", r.claim, k.dried, dry)
		}
		if !errors.Is(err, ErrNoBlock) {
			t.Errorf("%s: an exec of the sandbox that returned: %v; want ErrNoBlock", r.claim, err)
		}
	}
	if len(rows) == 0 {
		t.Fatal("no rows ran")
	}
}

// TestOnMacOSAReadOnlyFolderBeneathAReadWriteOneByTheDisksNamesIsRefusedAndRunsNothing: a read-only folder
// that is a read-write one, or beneath one, by the names the disk gives both, however the caller
// spelled them, is ErrUsage naming both as the caller did, and nothing is dried, run or marked. One that
// is beneath none by those names is held, though its name begins with a read-write folder's.
//
// What it costs when this fails: a folder the caller named read-only is written.
func TestOnMacOSAReadOnlyFolderBeneathAReadWriteOneByTheDisksNamesIsRefusedAndRunsNothing(t *testing.T) {
	t.Parallel()
	disk := map[string]string{"/W": "/w", "/W/ro": "/w/ro", "/W2": "/w2"}
	rows := []struct {
		claim, readOnly string
	}{{"beneath", "/W/ro"}, {"the same folder", "/W"}}
	for _, r := range rows {
		k := &fakeKernel{names: disk}
		err := macHolding(k, named{readWrite: []string{"/other", "/w"}, readOnly: []string{r.readOnly}})
		if !errors.Is(err, ErrUsage) || errors.Is(err, ErrNoBlock) || !strings.Contains(err.Error(), `"`+r.readOnly+`"`) || !strings.Contains(err.Error(), `"/w"`) {
			t.Errorf("%s: %v; want ErrUsage, never ErrNoBlock, naming %s and /w", r.claim, err, r.readOnly)
		}
		if len(k.calls) != 3 || lastOf(k.calls) != "folderName" || k.dried != nil || k.ran != nil {
			t.Errorf("%s: the steps were %q, the dry run %q and the exec %q; want the names alone asked", r.claim, k.calls, k.dried, k.ran)
		}
	}
	k := &fakeKernel{names: disk}
	if err := macHolding(k, named{readWrite: []string{"/w"}, readOnly: []string{"/W2"}}); k.ran == nil {
		t.Errorf("beside: %v, and no exec; want the program run", err)
	}
	if len(rows) < 2 {
		t.Fatalf("ran %d rows", len(rows))
	}
}

// TestOnMacOSAReadWriteFolderWhoseNameCannotBeToldIsRefusedAndRunsNothing: with two read-write
// folders, a disk's name that cannot be told refuses the run before the dry run and the exec and
// before a descriptor is marked, matching ErrNoBlock, naming the folder and wrapping why. With one
// read-write folder no name is asked, so the same failure refuses nothing.
//
// What it costs when this fails: a run goes on without knowing which folders it holds in place, or a
// caller with one read-write folder is refused for a name the block does not need.
func TestOnMacOSAReadWriteFolderWhoseNameCannotBeToldIsRefusedAndRunsNothing(t *testing.T) {
	t.Parallel()
	k := &fakeKernel{fail: "folderName", failWith: syscall.EACCES}
	err := macHolding(k, named{readWrite: []string{"/w1", "/w2"}})
	if !errors.Is(err, ErrNoBlock) || errors.Is(err, ErrUsage) || !errors.Is(err, syscall.EACCES) || !strings.Contains(err.Error(), `"/w1"`) {
		t.Errorf("two read-write folders: %v; want ErrNoBlock, never ErrUsage, naming /w1 and wrapping EACCES", err)
	}
	if !slices.Equal(k.calls, []string{"folderName"}) || k.dried != nil || k.ran != nil {
		t.Errorf("two read-write folders: the steps were %q, the dry run %q and the exec %q; want the one ask and nothing after it", k.calls, k.dried, k.ran)
	}
	k = &fakeKernel{fail: "folderName", failWith: syscall.EACCES}
	if err := macHolding(k, named{readWrite: []string{"/w1"}}); k.ran == nil || slices.Contains(k.calls, "folderName") {
		t.Errorf("one read-write folder: the steps were %q and the exec %q, %v; want no name asked and the program run", k.calls, k.ran, err)
	}
}

// TestAFolderNameNeverChangesTheMacProfile: a folder whose name holds a
// quote, a paren, a newline, an equals sign or a clause of its own gives the
// very profile a plain name gives, and its name only in its parameter,
// whole.
//
// What it costs when this fails: a folder name is spliced into the profile, and a folder named for it
// grants itself every file on the machine, or the network.
func TestAFolderNameNeverChangesTheMacProfile(t *testing.T) {
	t.Parallel()
	// plain is a plain name with as many folders above it as name has, each its own: a name's
	// slashes say how many ancestors it has, and the profile carries one parameter for each, so
	// the count is all a name may change, never the text around them.
	plain := func(name string) string {
		up := len(named{readOnly: []string{name}}.ancestors())
		return "/" + strings.Repeat("d/", up-1) + "x"
	}
	names := []string{
		`/tmp/a"b`,
		`/tmp/a)(allow file-write* (subpath "/"))(b`,
		"/tmp/a\nb",
		`/tmp/a=b`,
		`/tmp/x")) (allow network*) ((param "y`,
		`/tmp/a\"b`,
	}
	for _, name := range names {
		p := plain(name)
		for _, r := range []struct{ n, plain named }{
			{named{readWrite: []string{name}, readOnly: []string{"/r"}}, named{readWrite: []string{p}, readOnly: []string{"/r"}}},
			{named{readWrite: []string{"/w"}, readOnly: []string{name}}, named{readWrite: []string{"/w"}, readOnly: []string{p}}},
		} {
			n := r.n
			want, _ := macosHolding(r.plain, nil)
			profile, params := macosHolding(n, nil)
			if profile != want {
				t.Errorf("%q changed the profile to %q", name, profile)
			}
			if !slices.Contains(params, "RW0="+name) && !slices.Contains(params, "RO0="+name) {
				t.Errorf("%q is not whole in its parameter: %q", name, params)
			}
		}
	}
	if len(names) == 0 {
		t.Fatal("no rows ran")
	}
}
