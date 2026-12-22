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
	tids, err := threadIDs(r, pid)
	if err != nil {
		return Switches{}, err
	}
	for _, tid := range tids {
		b, err := r.read(r.fd, strconv.Itoa(pid)+"/task/"+strconv.Itoa(tid)+"/status")
		if readGone(err) {
			continue
		}
		if err != nil {
			return Switches{}, fmt.Errorf("proc: reading the status of thread %d of process %d: %w", tid, pid, err)
		}
		of, err := splitSwitches(string(b))
		if err != nil {
			return Switches{}, fmt.Errorf("proc: the status of thread %d of process %d: %w", tid, pid, err)
		}
		s = split(s.Voluntary+of.Voluntary, s.Involuntary+of.Involuntary)
	}
	if !s.TotalRead {
		return Switches{}, errNoProcess
	}
	return s, nil
}

// split is a Switches of the two counts and their sum, each read.
func split(voluntary, involuntary uint64) Switches {
	return Switches{Voluntary: voluntary, VoluntaryRead: true, Involuntary: involuntary, InvoluntaryRead: true, Total: voluntary + involuntary, TotalRead: true}
}

// splitSwitches is the Switches of a thread's status (statusSwitches).
func splitSwitches(status string) (Switches, error) {
	voluntary, involuntary, err := statusSwitches(status)
	if err != nil {
		return Switches{}, err
	}
	return split(voluntary, involuntary), nil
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
	return split(uint64(voluntary), uint64(involuntary)), nil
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
