package proc

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the proc mount is read below procOwn's descriptor, as Table reads it
)

// switchesHere is whether SwitchesOf reads this system.
const switchesHere = true

// switchesOf is pid's switches. This process's are its own totals (ownSwitches). Another's are the
// sum over each thread /proc/<pid>/task lists of the two counts in its status, below the proc mount
// procOwn checks: a thread that ends while it is read is left out, and so is its count; a process
// all of whose threads end so is no process.
func switchesOf(pid int) (s Switches, err error) {
	if pid == os.Getpid() {
		return ownSwitches(unix.Getrusage)
	}
	r, err := procOwn(procFS{dir: procMount})
	if err != nil {
		return Switches{}, err
	}
	defer func() { err = errors.Join(err, r.close()) }()
	tasks := strconv.Itoa(pid) + "/task"
	names, err := r.names(tasks)
	if readGone(err) {
		return Switches{}, errNoProcess
	}
	if err != nil {
		return Switches{}, fmt.Errorf("proc: listing the threads of process %d: %w", pid, err)
	}
	read := false
	for _, tid := range pidNames(names) {
		b, err := r.read(r.fd, tasks+"/"+strconv.Itoa(tid)+"/status")
		if readGone(err) {
			continue
		}
		if err != nil {
			return Switches{}, fmt.Errorf("proc: reading the status of thread %d of process %d: %w", tid, pid, err)
		}
		voluntary, involuntary, err := statusSwitches(string(b))
		if err != nil {
			return Switches{}, fmt.Errorf("proc: the status of thread %d of process %d: %w", tid, pid, err)
		}
		s.Voluntary += voluntary
		s.Involuntary += involuntary
		read = true
	}
	if !read {
		return Switches{}, errNoProcess
	}
	s.Total = s.Voluntary + s.Involuntary
	s.VoluntaryRead, s.InvoluntaryRead, s.TotalRead = true, true, true
	return s, nil
}

// ownSwitches is this process's switches by get, getrusage's RUSAGE_SELF: ru_nvcsw and ru_nivcsw,
// which keep the counts of its threads that have ended, so a later read never gives less. A
// negative figure, as a 32-bit long gives past 2^31, is an error, never a count.
func ownSwitches(get func(who int, ru *unix.Rusage) error) (Switches, error) {
	var ru unix.Rusage
	if err := get(unix.RUSAGE_SELF, &ru); err != nil {
		return Switches{}, fmt.Errorf("proc: getrusage(RUSAGE_SELF): %w", err)
	}
	voluntary, involuntary := int64(ru.Nvcsw), int64(ru.Nivcsw) //nolint:unconvert // a 32-bit system's are int32
	if voluntary < 0 || involuntary < 0 {
		return Switches{}, fmt.Errorf("proc: getrusage(RUSAGE_SELF) gave this process a negative count of context switches, %d voluntary and %d involuntary", voluntary, involuntary)
	}
	s := Switches{Voluntary: uint64(voluntary), Involuntary: uint64(involuntary)}
	s.Total = s.Voluntary + s.Involuntary
	s.VoluntaryRead, s.InvoluntaryRead, s.TotalRead = true, true, true
	return s, nil
}

// readGone is whether err is a read below the proc mount of a process or thread that has ended.
func readGone(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ESRCH)
}

// statusSwitches is the voluntary_ctxt_switches and nonvoluntary_ctxt_switches lines of a thread's
// status. A status missing either, or with one that is not a count, is an error, never a 0.
func statusSwitches(status string) (voluntary, involuntary uint64, err error) {
	var seen [2]bool
	for line := range strings.Lines(status) {
		key, value, _ := strings.Cut(line, ":")
		var into *uint64
		switch key {
		case "voluntary_ctxt_switches":
			into, seen[0] = &voluntary, true
		case "nonvoluntary_ctxt_switches":
			into, seen[1] = &involuntary, true
		default:
			continue
		}
		if *into, err = strconv.ParseUint(strings.TrimSpace(value), 10, 64); err != nil {
			return 0, 0, fmt.Errorf("its %s line: %w", key, err)
		}
	}
	if !seen[0] || !seen[1] {
		return 0, 0, errors.New("it has no voluntary_ctxt_switches or no nonvoluntary_ctxt_switches line")
	}
	return voluntary, involuntary, nil
}
