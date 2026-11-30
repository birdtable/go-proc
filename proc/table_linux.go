package proc

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the table is read below one descriptor by openat2 with RESOLVE_NO_XDEV, which syscall does not give
)

// tableHere is whether StartOf and Table read this system's process table, and footprintHere the
// figure Footprint gives.
const (
	tableHere     = true
	footprintHere = FootprintPSS
)

// startOf is pid's start, from its stat below the proc mount procOwn checks.
func startOf(pid int) (b Born, err error) {
	r, err := procOwn(procFS{dir: procMount})
	if err != nil {
		return Born{}, err
	}
	defer func() { err = errors.Join(err, r.close()) }()
	zero, err := bootOf(r)
	if err != nil {
		return Born{}, err
	}
	_, born, err := leader(r, pid)
	if err != nil {
		return Born{}, err
	}
	zero.count = born
	return zero, nil
}

// bootOf is a Born of no count read below r: its unit the clock tick, this boot's start from stat's
// btime line, and its place.
func bootOf(r procRoot) (Born, error) {
	where, err := place(r)
	if err != nil {
		return Born{}, err
	}
	b, err := r.read(r.fd, "stat")
	if err != nil {
		return Born{}, fmt.Errorf("proc: reading stat: %w", err)
	}
	for line := range strings.Lines(string(b)) {
		if rest, ok := strings.CutPrefix(line, "btime "); ok {
			boot, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
			if err != nil {
				return Born{}, fmt.Errorf("proc: stat's btime: %w", err)
			}
			return Born{unit: clockTick, boot: boot, place: where}, nil
		}
	}
	return Born{}, errors.New("proc: stat has no btime line")
}

// table is Table: each process's stat below the proc mount procOwn checks, from one listing of it.
func table() (procs map[int]Proc, err error) {
	r, err := procOwn(procFS{dir: procMount})
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, r.close()) }()
	zero, err := bootOf(r)
	if err != nil {
		return nil, err
	}
	fd, err := r.at(r.fd, ".", unix.O_RDONLY|unix.O_DIRECTORY, below)
	if err != nil {
		return nil, err
	}
	dir := os.NewFile(uintptr(fd), procMount)
	names, err := dir.Readdirnames(-1)
	if err = errors.Join(err, dir.Close()); err != nil {
		return nil, err
	}
	return tableOf(names, func(pid int) (Proc, error) { return procOf(r, pid, zero) })
}

// tableOf is Table from a listing of /proc's names, each pid's Proc by read. A name that is no pid,
// a process gone, and one whose stat this process is refused, as hidepid=noaccess refuses another
// user's to all but root, are left out; any other failure fails the table.
func tableOf(names []string, read func(pid int) (Proc, error)) (map[int]Proc, error) {
	procs := make(map[int]Proc, len(names))
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err != nil || pid < 1 {
			continue
		}
		p, err := read(pid)
		switch {
		case errors.Is(err, errNoProcess), errors.Is(err, os.ErrPermission):
			continue
		case err != nil:
			return nil, err
		}
		procs[pid] = p
	}
	return procs, nil
}

// procOf is pid's Proc from its stat below r, its Born zero's with the count set: the name between
// the first '(' and the last ')', and after it the parent (the second field), group (third), user
// and system time in ticks (twelfth and thirteenth), start in ticks (twentieth) and resident set in
// pages (twenty-second).
func procOf(r procRoot, pid int, zero Born) (Proc, error) {
	name, fields, err := statNamed(r, pid)
	if err != nil {
		return Proc{}, err
	}
	if len(fields) < 22 {
		return Proc{}, fmt.Errorf("the stat of process %d has %d fields after its name", pid, len(fields))
	}
	var n [6]int64
	for i, at := range []int{1, 2, 11, 12, 19, 21} {
		if n[i], err = strconv.ParseInt(fields[at], 10, 64); err != nil {
			return Proc{}, fmt.Errorf("the stat of process %d: %w", pid, err)
		}
	}
	zero.count = uint64(n[4]) //nolint:gosec // G115: a start in ticks is not negative
	return Proc{
		PID: pid, PPID: int(n[0]), Group: int(n[1]), Born: zero, Name: name,
		Resident: n[5] * int64(os.Getpagesize()), ResidentRead: true, CPU: time.Duration(n[2]+n[3]) * clockTick, CPURead: true,
	}, nil
}
