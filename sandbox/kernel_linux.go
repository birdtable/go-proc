//go:build linux

package sandbox

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// sunPath is the kernel's own: a uint holds neither difference unless syscall's sockaddr_un holds sunPath bytes.
const _, _ = uint(sunPath - len(syscall.RawSockaddrUnix{}.Path)), uint(len(syscall.RawSockaddrUnix{}.Path) - sunPath)

// linuxKernel is the kernel the Linux block asks, through package syscall and
// x/sys. Its Landlock calls are in landlock_linux.go.
type linuxKernel struct{}

// noNewPrivs sets no_new_privs on the thread runLinux locks: x/sys's Prctl
// is a Syscall, not a RawSyscall, and the locked goroutine stays on it.
func (linuxKernel) noNewPrivs() error {
	return unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)
}

// closeAtExec marks fd and every descriptor above it to close at exec
// (CLOSE_RANGE_CLOEXEC), so the Go runtime keeps its own until then.
func (linuxKernel) closeAtExec(fd int) error {
	return unix.CloseRange(uint(fd), math.MaxUint32, unix.CLOSE_RANGE_CLOEXEC)
}

func (linuxKernel) stdioFamilies() ([3]int, error) {
	return socketFamilies(func(fd int) (int, error) {
		return syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_DOMAIN)
	})
}

// procFDs stats /proc/self/fd, without which RunHolding runs nothing.
func (linuxKernel) procFDs() error {
	_, err := os.Stat("/proc/self/fd")
	return err
}

// nullDevice opens the null device as restrict does for its rule, and closes it.
func (linuxKernel) nullDevice() error {
	fd, err := openNull(nullPath)
	if err != nil {
		return err
	}
	return errors.Join(syscall.Close(fd))
}

// tempFolder is the temporary folder by its real path, as holdOutside makes
// the probe's folder under it.
func (linuxKernel) tempFolder() (string, error) {
	return filepath.EvalSymlinks(os.TempDir())
}

// restrict makes the ruleset, with each rule's folder opened here first, and
// restricts this thread to it. A folder is opened by O_PATH with no link
// followed in any name of its path, and given to the kernel by its descriptor
// (restrictHeld): the rule then grants the folder that was opened, even if a
// link took its place, or the place of a folder above it, since it was
// checked. Each descriptor is closed once the ruleset is made.
func (linuxKernel) restrict(handledFS, scoped uint64, rules []pathRule) (err error) {
	held, err := openRules(rules)
	defer func() {
		for _, r := range held {
			err = errors.Join(err, syscall.Close(r.fd))
		}
	}()
	if err != nil {
		return err
	}
	return restrictHeld(handledFS, scoped, held)
}

// heldRule is a rule whose folder is open, by its descriptor.
type heldRule struct {
	pathRule
	fd int
}

// errNotNull is a name that opens, but not as the null device.
var errNotNull = errors.New("it is not the null device, the character device 1:3")

// openNull opens the null device at name by O_PATH, following no link in any
// name of its path, and returns its descriptor, which the caller closes. The
// device is told by that descriptor, so the rule given by it grants the device
// that was told, whatever takes its place after. A link opens as the link, and
// is refused as no device.
func openNull(name string) (int, error) {
	fd, err := unix.Openat2(unix.AT_FDCWD, name, &unix.OpenHow{
		Flags:   unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return -1, &os.PathError{Op: "open", Path: name, Err: err}
	}
	var st unix.Statx_t
	err = unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_TYPE, &st)
	if err == nil && (st.Mode&unix.S_IFMT != unix.S_IFCHR || st.Rdev_major != 1 || st.Rdev_minor != 3) {
		err = errNotNull
	}
	if err != nil {
		return -1, errors.Join(&os.PathError{Op: "stat", Path: name, Err: err}, syscall.Close(fd))
	}
	return fd, nil
}

// openRules opens each rule's folder by O_PATH, following no link in any name
// of its path, and returns those it opened, which the caller closes, with the
// first error. Each folder is named by its real path, so a link anywhere in
// it was put there since it was checked: a link in a folder above is refused
// with ELOOP, and the folder itself, if it is a link, with ENOTDIR. The null
// device's rule is opened by openNull.
func openRules(rules []pathRule) ([]heldRule, error) {
	held := make([]heldRule, 0, len(rules))
	for _, r := range rules {
		if r.dir == nullPath {
			null, err := openNull(r.dir)
			if err != nil {
				return held, err
			}
			held = append(held, heldRule{r, null})
			continue
		}
		dir, err := unix.Openat2(unix.AT_FDCWD, r.dir, &unix.OpenHow{
			Flags:   unix.O_PATH | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC,
			Resolve: unix.RESOLVE_NO_SYMLINKS,
		})
		if err != nil {
			return held, &os.PathError{Op: "open", Path: r.dir, Err: err}
		}
		held = append(held, heldRule{r, dir})
	}
	return held, nil
}

// holdOutside binds the probe's two Unix sockets in a folder made for them
// under the folder under, or the temporary folder when under is "", by its
// real path, each closed at exec, so the program does not inherit them, and
// writes its file there. A folder whose sockets' paths could outgrow sun_path
// is refused by name before anything is made, and the made folder's real path
// is measured again. Each socket and the file are made their owner's to read
// and write whatever the umask, since a connect needs write on the socket: a
// refusal is then not the host's. The stream listens with room for the
// control's connect and the probe's.
func (k linuxKernel) holdOutside(under string) (held, error) {
	if under == "" {
		var err error
		if under, err = k.tempFolder(); err != nil {
			return held{}, err
		}
	}
	if err := probeFits(under); err != nil {
		return held{}, err
	}
	made, err := os.MkdirTemp(under, "netblock-")
	if err != nil {
		return held{}, err
	}
	dir, err := filepath.EvalSymlinks(made)
	if err == nil {
		err = probeFits(filepath.Dir(dir))
	}
	if err != nil {
		return held{}, errors.Join(err, os.RemoveAll(made))
	}
	h := held{stream: -1, dgram: -1, names: [3]int{-1, -1, -1}, dir: dir, streamPath: filepath.Join(dir, "s"), dgramPath: filepath.Join(dir, "d"), filePath: filepath.Join(dir, "f")}
	if h.stream, err = boundAt(syscall.SOCK_STREAM, h.streamPath); err == nil {
		err = syscall.Listen(h.stream, 2)
	}
	if err == nil {
		h.dgram, err = boundAt(syscall.SOCK_DGRAM, h.dgramPath)
	}
	if err == nil {
		err = os.WriteFile(h.filePath, []byte{0}, 0o600)
	}
	if err == nil {
		err = os.Chmod(h.filePath, 0o600)
	}
	if err != nil {
		return held{}, errors.Join(err, k.release(h))
	}
	return h, nil
}

// unlink opens the names of h's sockets and of its file by O_PATH, following no
// link, and removes the folder with nothing yet restricted. Each is then reached
// through /proc/self/fd by the name's descriptor, never the socket's own, and each
// reach is a new open or connect, which Landlock judges as it does one by path: it
// walks up from the name's own entry, which keeps its folders once unlinked.
func (linuxKernel) unlink(h held) (held, error) {
	for i, name := range []*string{&h.streamPath, &h.dgramPath, &h.filePath} {
		fd, err := unix.Open(*name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return h, fmt.Errorf("%w: %w", errProbeNames, &os.PathError{Op: "open", Path: *name, Err: err})
		}
		h.names[i], *name = fd, "/proc/self/fd/"+strconv.Itoa(fd)
	}
	if err := os.RemoveAll(h.dir); err != nil {
		return h, fmt.Errorf("remove the folder: %w", err)
	}
	h.dir = ""
	return h, nil
}

// boundAt is a Unix socket of typ, closed at exec, bound at path and made
// its owner's to read and write.
func boundAt(typ int, path string) (int, error) {
	fd, err := syscall.Socket(syscall.AF_UNIX, typ|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: path}); err != nil {
		return -1, errors.Join(err, syscall.Close(fd))
	}
	if err := syscall.Chmod(path, 0o600); err != nil {
		return -1, errors.Join(err, syscall.Close(fd))
	}
	return fd, nil
}

// reach connects a new stream socket to h's stream, sends one datagram from
// a new socket to h's datagram socket by sendto, closing both, makes an
// AF_INET stream socket and closes it, connecting nowhere, and opens h's
// file to read and to write, closing each. Landlock judges a file when it is
// opened.
func (linuxKernel) reach(h held) reached {
	var r reached
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err == nil {
		err = errors.Join(syscall.Connect(fd, &syscall.SockaddrUnix{Name: h.streamPath}), syscall.Close(fd))
	}
	r.stream = err
	fd, err = syscall.Socket(syscall.AF_UNIX, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, 0)
	if err == nil {
		err = errors.Join(syscall.Sendto(fd, []byte{0}, 0, &syscall.SockaddrUnix{Name: h.dgramPath}), syscall.Close(fd))
	}
	r.dgram = err
	fd, err = syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err == nil {
		err = syscall.Close(fd)
	}
	r.inet = err
	r.read = opened(h.filePath, syscall.O_RDONLY)
	r.write = opened(h.filePath, syscall.O_WRONLY)
	return r
}

// opened opens path with mode, closed at exec, and closes it.
func opened(path string, mode int) error {
	fd, err := syscall.Open(path, mode|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	return syscall.Close(fd)
}

// release closes h's sockets and names, those made, and removes its folder unless
// unlink did. With the files open the ruleset handles no right a removal asks for,
// and the filter closes no call of one, so this thread may remove it.
func (linuxKernel) release(h held) error {
	var errs []error
	for _, fd := range append([]int{h.stream, h.dgram}, h.names[:]...) {
		if fd >= 0 {
			errs = append(errs, syscall.Close(fd))
		}
	}
	if h.dir != "" {
		errs = append(errs, os.RemoveAll(h.dir))
	}
	return errors.Join(errs...)
}

// loadFilter sets prog on every thread. The kernel takes the program's
// length in 16 bits, and its instructions as syscall lays them out.
func (linuxKernel) loadFilter(prog []sockFilter) error {
	n := len(prog)
	if n == 0 || n > math.MaxUint16 {
		return syscall.EINVAL
	}
	a, ok := filterArches()[builtArch]
	if !ok {
		return syscall.EINVAL
	}
	filter := make([]syscall.SockFilter, n)
	for i, in := range prog {
		filter[i] = syscall.SockFilter{Code: in.Code, Jt: in.Jt, Jf: in.Jf, K: in.K}
	}
	fprog := syscall.SockFprog{Len: uint16(n), Filter: &filter[0]}
	r1, _, errno := syscall.RawSyscall(uintptr(a.seccomp), seccompSetModeFilter, seccompFilterFlags, uintptr(unsafe.Pointer(&fprog))) //nolint:gosec // G103: the call takes its program by address, and syscall has no wrapper
	return filterLoaded(r1, errno)
}

func (linuxKernel) exec(prog string, argv, env []string) error {
	return syscall.Exec(prog, argv, env) //nolint:forbidigo,gosec // G204: the block's own exec, of the program by the absolute path its caller gave, behind what was just set
}
