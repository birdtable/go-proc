package proc

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: the shim execs the program, which os does not do

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the shim reads its auxiliary vector and its socket's peer, and sets its output by dup3, on every processor
)

// leaveMark is the argv[1] of the shim a Start with Detached.LeaveUnit or LeaveUnitBy starts its program through:
// the caller's own binary, which systemd-run execs by leaveSelf, with the scope's name as argv[2].
//
// It stands in argv[1], where the marks of the other shims are argv[0], as systemd-run sets argv[0]
// itself. So every program that imports proc answers to a first argument, which another user may
// choose: a sudo rule for any argument, a setuid program, a word handed in from outside. The shim
// execs what a file it is handed names, so it acts only (leaveAllowed)
//   - with argv[0] leaveSelf and three arguments in all, as newLeaving gives them;
//   - where AT_SECURE says its exec gave it no more rights: no setuid, setgid or file capabilities;
//   - where the kernel recorded that the other end of the Unix socket at leaveTalk was made by this
//     process's parent, with this process's own user and group.
//
// What is left is a parent of that user and group that hands over the descriptors itself. Other
// groups, and capabilities it passes on, are not compared. A process with the mark that is not so
// started exits 127, with nothing read, written or run, and never reaches the program's own main.
const leaveMark = "go-proc-leave-unit-shim"

// The descriptors the shim is handed, in the order of newLeaving's ExtraFiles: its end of the socket
// pair, the caller's binary, which it is run from, the program's output, and the program (leaveSpecOf).
const (
	leaveTalk = 3 + iota
	leaveExe
	leaveOut
	leaveSpec
)

// leaveSelf is the path systemd-run execs the shim by: leaveExe.
const leaveSelf = "/proc/self/fd/4"

// What the shim reports, each with an errno or 0 after it.
const (
	leaveReady     byte = 'r' // it is in its scope and in the program's folder, and waits for shimGo
	leaveElsewhere byte = 'e' // it is not in the scope
	leaveStart     byte = 'p' // the program's folder could not be entered, or the program not started
	leaveStep      byte = 's' // any other step failed
)

// atSecure is AT_SECURE of the auxiliary vector (getauxval(3)), which x/sys does not name.
const atSecure = 23

// init is the shim, in a process started with leaveMark as its argv[1]; it returns at once in every
// other.
func init() { //nolint:gochecknoinits // the shim runs before main, in the caller's own binary
	if len(os.Args) > 1 && os.Args[1] == leaveMark {
		if leaveOurs(os.Args) {
			leaveShim(os.Args[2])
		}
		os.Exit(127) //nolint:forbidigo // the shim is its own main, and one that did not exec the program ends here
	}
}

// leaveOurs is leaveAllowed of this process, started with argv. It only asks the kernel.
func leaveOurs(argv []string) bool {
	aux, unread := unix.Auxv()
	peer, unasked := unix.GetsockoptUcred(leaveTalk, unix.SOL_SOCKET, unix.SO_PEERCRED)
	own := unix.Ucred{Pid: int32(os.Getppid()), Uid: uint32(os.Geteuid()), Gid: uint32(os.Getegid())} //nolint:forbidigo,gosec // the parent's pid and this process's ids, each as the kernel gives it, in the type of its record
	return leaveAllowed(argv, aux, unread, peer, unasked, own)
}

// leaveAllowed is whether a process started with argv is the shim, by leaveMark's rules: aux is its
// auxiliary vector, peer who made its socket, and own its parent's pid and its own user and group.
func leaveAllowed(argv []string, aux [][2]uintptr, unread error, peer *unix.Ucred, unasked error, own unix.Ucred) bool {
	// A pid of 0 is a process outside this pid namespace, and two of those are not one.
	return len(argv) == 3 && argv[0] == leaveSelf && plainExec(aux, unread) && unasked == nil &&
		peer.Pid > 0 && peer.Pid == own.Pid && peer.Uid == own.Uid && peer.Gid == own.Gid
}

// plainExec is whether aux, a process's auxiliary vector, says its exec gave it no right its starter
// did not have. One that could not be read, or does not say, is a no.
func plainExec(aux [][2]uintptr, err error) bool {
	at := slices.IndexFunc(aux, func(a [2]uintptr) bool { return a[0] == atSecure })
	return err == nil && at >= 0 && aux[at][1] == 0
}

// leaveShim takes the shim's steps, and reports the one that failed; it returns only then.
func leaveShim(unit string) {
	talk := os.NewFile(leaveTalk, "go-proc-leave-shim")
	step, err := leaveSteps(talk, unit)
	var errno syscall.Errno
	errors.As(err, &errno)
	// Start goes by chdir's and execve's errnos alone, which fit a byte. On mips not all do: EDQUOT is 1133.
	_, _ = talk.Write([]byte{step, byte(errno)}) //nolint:errcheck // a report not written is an end, which Start refuses
}

// leaveSteps makes each descriptor it was handed close on exec, so the program has none of them; sees
// that this process is in the scope unit; gives the program its output, in the place of systemd-run's
// stderr, and its folder; says it is ready on talk; and execs the program once Start says shimGo. A
// Start that refuses, or has died, says nothing, and nothing is run.
func leaveSteps(talk *os.File, unit string) (byte, error) {
	for fd := leaveTalk; fd <= leaveSpec; fd++ {
		syscall.CloseOnExec(fd)
	}
	own, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return leaveStep, fmt.Errorf("reading the shim's cgroup: %w", err)
	}
	if !inScope(own, unit) {
		return leaveElsewhere, nil
	}
	b, err := io.ReadAll(os.NewFile(leaveSpec, "go-proc-spec"))
	if err != nil {
		return leaveStep, fmt.Errorf("reading the program: %w", err)
	}
	path, dir, argv, env, ok := leaveSpecIn(b)
	if !ok {
		return leaveStep, syscall.EINVAL
	}
	for _, fd := range [...]int{1, 2} {
		if err := unix.Dup3(leaveOut, fd, 0); err != nil {
			return leaveStep, fmt.Errorf("giving the program its output: %w", err)
		}
	}
	if dir != "" {
		if err := shimTry(false)(func() error { return unix.Chdir(dir) }); err != nil {
			return leaveStart, err
		}
	}
	if _, err := talk.Write([]byte{leaveReady, 0}); err != nil {
		return leaveStep, fmt.Errorf("saying that the shim is ready: %w", err)
	}
	var word [1]byte
	if _, err := talk.Read(word[:]); err != nil || word[0] != shimGo {
		return leaveStep, syscall.ECANCELED
	}
	err = syscall.Exec(path, argv, env) //nolint:forbidigo,gosec // the shim's own exec, of the program Start was given
	return leaveStart, fmt.Errorf("execing the program: %w", err)
}

// inScope is whether own, a process's /proc/<pid>/cgroup, places it in the scope unit itself: by the
// cgroup v2 line alone, so a process of a system that has none is in no scope here.
func inScope(own []byte, unit string) bool {
	p, ok := ownCgroup(own)
	return ok && filepath.Base(p) == unit
}

// leaveSpecIn reads what leaveSpecOf wrote; ok is false where b is not that.
func leaveSpecIn(b []byte) (path, dir string, argv, env []string, ok bool) {
	all, ended := strings.CutSuffix(string(b), "\x00")
	words := strings.Split(all, "\x00")
	if !ended || len(words) < 3 {
		return "", "", nil, nil, false
	}
	n, err := strconv.Atoi(words[2])
	if err != nil || n < 1 || n > len(words)-3 {
		return "", "", nil, nil, false
	}
	return words[0], words[1], words[3 : 3+n], words[3+n:], true
}
