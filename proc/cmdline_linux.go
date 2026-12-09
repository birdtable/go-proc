package proc

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: a cmdline is opened below the proc mount by openat2, in x/sys alone
)

// cmdlineMax is the most bytes of a cmdline Cmdlines reads: past it, the process is left out, and
// the read ends one byte past it. Exec allows a program arguments of up to a quarter of its stack
// limit, 2 MiB at the usual 8 MiB, so a process started with 1 to 2 MiB of them is an ordinary one,
// and this cap leaves it out too. A program may also set its argument area anywhere in its own
// memory, of any size, by prctl(PR_SET_MM_MAP), with no capability.
const cmdlineMax = 1 << 20

// argvMax is the most arguments of a cmdline Cmdlines splits: past it, the process is left out. It is
// counted before the split, so a cmdline of NULs alone costs its count and no list.
const argvMax = 65536

// cmdlines is Cmdlines: each process's cmdline below the proc mount procOwn checks, from one listing
// of it (pidsBelow), each read by readCapped. A cmdline that is refused, gone or empty, as a kernel
// thread's and a zombie's are, is left out, as is one past cmdlineMax bytes or argvMax arguments
// (argvOf). The listing ends at cmdlinesBudget, partial, with ErrCmdlinesBudget.
func cmdlines() (list []Cmdline, err error) {
	r, err := procOwn(procFS{dir: procMount})
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, r.close()) }()
	pids, err := pidsBelow(r)
	if err != nil {
		return nil, err
	}
	return listCmdlines(pids, func(pid int) ([]string, bool) {
		b, err := r.readCapped(r.fd, strconv.Itoa(pid)+"/cmdline", cmdlineMax)
		if err != nil {
			return nil, false
		}
		return argvOf(b)
	})
}

// readCapped is the file rel below dir, as read opens it, read by readUpTo: never more than max+1
// bytes, so b past max is a file past it.
func (r procRoot) readCapped(dir int, rel string, max int) ([]byte, error) {
	fd, err := r.at(dir, rel, unix.O_RDONLY, below)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), rel)
	b, err := readUpTo(f, max)
	return b, errors.Join(err, f.Close())
}

// readUpTo is what src gives up to its end or max+1 bytes, whichever is first: a read that ends past
// max is one of a source past max, which is not read further.
func readUpTo(src io.Reader, max int) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(src, int64(max)+1))
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller drops the error: an unread cmdline is left out
	}
	return b, nil
}

// argvOf is the arguments of a cmdline read by readUpTo, and whether it holds them: none where it is
// empty, past cmdlineMax bytes, or past argvMax arguments, counted before it is split.
func argvOf(b []byte) ([]string, bool) {
	if len(b) == 0 || len(b) > cmdlineMax {
		return nil, false
	}
	b = bytes.TrimSuffix(b, []byte{0})
	if bytes.Count(b, []byte{0}) >= argvMax {
		return nil, false
	}
	return strings.Split(string(b), "\x00"), true
}
