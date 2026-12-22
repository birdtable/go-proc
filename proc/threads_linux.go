package proc

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: a thread's folder is held open below procOwn's descriptor, as Table reads the mount
)

// threadsHere is whether ThreadsOf reads this system.
const threadsHere = true

// threadsOf is pid's threads below the system's proc mount.
func threadsOf(pid int) ([]Thread, error) { return threadsIn(procFS{dir: procMount}, pid) }

// threadsIn is ThreadsOf below the proc mount p, which procOwn checks: a thread that ends while it
// is read is left out, and a process none of whose threads is left is no process.
func threadsIn(p procFS, pid int) (threads []Thread, err error) {
	r, err := procOwn(p)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, r.close()) }()
	zero, err := bootOf(r)
	if err != nil {
		return nil, err
	}
	tids, err := threadIDs(r, pid)
	if err != nil {
		return nil, err
	}
	slices.Sort(tids)
	for _, tid := range tids {
		thread, err := threadAt(r, pid, tid, zero)
		if errors.Is(err, errNoProcess) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("proc: reading thread %d of process %d: %w", tid, pid, err)
		}
		threads = append(threads, thread)
	}
	if len(threads) == 0 {
		return nil, errNoProcess
	}
	return threads, nil
}

// threadIDs is the id of each thread <pid>/task below r lists. A pid no process has is errNoProcess.
func threadIDs(r procRoot, pid int) ([]int, error) {
	names, err := r.names(strconv.Itoa(pid) + "/task")
	if readGone(err) {
		return nil, errNoProcess
	}
	if err != nil {
		return nil, fmt.Errorf("proc: listing the threads of process %d: %w", pid, err)
	}
	return pidNames(names), nil
}

// threadAt opens thread tid's folder below pid's and reads the thread from it (threadFrom).
func threadAt(r procRoot, pid, tid int, zero Born) (thread Thread, err error) {
	dir, err := r.at(r.fd, strconv.Itoa(pid)+"/task/"+strconv.Itoa(tid), unix.O_PATH|unix.O_DIRECTORY, below)
	if readGone(err) {
		return Thread{}, errNoProcess
	}
	if err != nil {
		return Thread{}, err
	}
	defer func() { err = errors.Join(err, unix.Close(dir)) }()
	return threadFrom(r, dir, pid, tid, zero)
}

// threadFrom is thread tid of process pid from the stat and the status below dir, its folder held
// open. The kernel ties an open folder to its thread, so both files are of one thread, whichever has
// the id by the second read. A thread that has ended, and one whose status names another process
// than pid, is errNoProcess: /proc/<tid>/task lists the whole process of any thread's id.
func threadFrom(r procRoot, dir, pid, tid int, zero Born) (Thread, error) {
	stat, err := r.read(dir, "stat")
	var status []byte
	if err == nil {
		status, err = r.read(dir, "status")
	}
	if readGone(err) {
		return Thread{}, errNoProcess
	}
	if err != nil {
		return Thread{}, err
	}
	name, fields, err := statParts(string(stat))
	if err != nil {
		return Thread{}, fmt.Errorf("its stat: %w", err)
	}
	if zero.count, err = strconv.ParseUint(fields[19], 10, 64); err != nil {
		return Thread{}, fmt.Errorf("its stat's start: %w", err)
	}
	tgid, err := statusTgid(string(status))
	if err != nil {
		return Thread{}, fmt.Errorf("its status: %w", err)
	}
	if tgid != pid {
		return Thread{}, errNoProcess
	}
	s, err := splitSwitches(string(status))
	if err != nil {
		return Thread{}, fmt.Errorf("its status: %w", err)
	}
	return Thread{ID: tid, Name: name, Born: zero, Switches: s}, nil
}

// statusTgid is the pid of the process a status's thread is of, its Tgid line. The Name line before
// it cannot hold one: the kernel writes a newline in a name as \n there.
func statusTgid(status string) (int, error) {
	_, after, ok := strings.Cut(status, "\nTgid:")
	if !ok {
		return 0, errors.New("it has no Tgid line")
	}
	line, _, _ := strings.Cut(after, "\n")
	tgid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		return 0, fmt.Errorf("its Tgid: %w", err)
	}
	return tgid, nil
}
