//go:build darwin

package proc

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

// proc calls libSystem on macOS as the sandbox block does (sandbox/spawn_darwin.go), with no cgo:
// each function is imported from libSystem here, a trampoline in libc_darwin_$GOARCH.s jumps to
// it, and syscall's syscall6, rawSyscall6, runtime_BeforeExec and runtime_AfterExec are linked by
// name, for the reasons that file gives. The functions:
//   - dlsym, which looks up the two private functions below by name as a call needs them, so a
//     macOS that no longer exports one refuses what needs it, and never fails to start;
//   - proc_pid_rusage, a process's phys_footprint (footprint), and its resident size and CPU time
//     for Table (rusage);
//   - proc_pidpath, the path of the file a process execs, whose base name is Table's Name (pidPath);
//   - proc_pidinfo, a process's struct proc_taskinfo, whose context switches SwitchesOf gives
//     (taskInfo), and its struct proc_bsdinfo, a child's parent, group, start and name for
//     SelfAndChildren (bsdInfoOf);
//   - proc_listpids, the pids of a process's children, for SelfAndChildren (childPids);
//   - posix_spawn and the calls that build its attributes and file actions, the Disclaim shim's
//     exec (disclaimExec);
//   - sysctl, a group's listing into a buffer of the caller's, in one call where it fits
//     (sysctlInto, for pgrpInto), which x/sys's SysctlKinfoProcSlice makes in two;
//   - waitid, whether a pid is still this process's own unreaped child (stillChild).
//
// The private functions, which libSystem re-exports from libquarantine and no public header
// declares: responsibility_get_pid_responsible_for_pid, a process's responsible process, and
// responsibility_spawnattrs_setdisclaim, which makes a spawn its own responsible process, as
// Terminal and LaunchServices do.

//go:linkname syscall6 syscall.syscall6
func syscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno) //nolint:revive // argument-limit: syscall's own signature, which the link must match

//go:linkname rawSyscall6 syscall.rawSyscall6
func rawSyscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno) //nolint:revive // argument-limit: syscall's own signature, which the link must match

//go:linkname beforeExec syscall.runtime_BeforeExec
func beforeExec()

//go:linkname afterExec syscall.runtime_AfterExec
func afterExec()

//go:cgo_import_dynamic libc_dlsym dlsym "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_proc_pid_rusage proc_pid_rusage "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_proc_pidpath proc_pidpath "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_posix_spawn posix_spawn "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_posix_spawnattr_init posix_spawnattr_init "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_posix_spawnattr_setflags posix_spawnattr_setflags "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_posix_spawnattr_destroy posix_spawnattr_destroy "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_posix_spawn_file_actions_init posix_spawn_file_actions_init "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_posix_spawn_file_actions_addinherit_np posix_spawn_file_actions_addinherit_np "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_posix_spawn_file_actions_destroy posix_spawn_file_actions_destroy "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_sysctl sysctl "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_proc_pidinfo proc_pidinfo "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_proc_listpids proc_listpids "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_waitid waitid "/usr/lib/libSystem.B.dylib"

// The trampolines' addresses, each set by its DATA line in libc_darwin_$GOARCH.s.
var (
	dlsymAddr, rusageAddr, spawnAddr, attrInitAddr, attrFlagsAddr            uintptr //nolint:gochecknoglobals // set by the assembly's DATA lines, the libc functions' trampolines
	attrDestroyAddr, actionsInitAddr, actionsInheritAddr, actionsDestroyAddr uintptr //nolint:gochecknoglobals // set by the assembly's DATA lines, the libc functions' trampolines
	pidPathAddr, sysctlAddr, pidInfoAddr, listPidsAddr, waitidAddr           uintptr //nolint:gochecknoglobals // set by the assembly's DATA lines, the libc functions' trampolines
)

const (
	// <dlfcn.h>'s RTLD_DEFAULT, (void *)-2: dlsym searches every image loaded.
	rtldDefault = ^uintptr(1)
	// <spawn.h>'s flags.
	spawnSetExec        = 0x0040
	spawnCloexecDefault = 0x4000
	// <sys/resource.h>'s RUSAGE_INFO_V4, the size of its struct rusage_info_v4 and the offsets of
	// its ri_user_time, ri_system_time, ri_resident_size and ri_phys_footprint, as clang gives
	// them on macOS 27.
	rusageInfoV4    = 4
	rusageV4Size    = 296
	userOffset      = 16
	systemOffset    = 24
	residentOffset  = 64
	footprintOffset = 72
	// <sys/proc_info.h>'s PROC_PIDPATHINFO_MAXSIZE, the most proc_pidpath writes.
	pidPathMax = 4096
	// <sys/proc_info.h>'s PROC_PIDTASKINFO, the size of its struct proc_taskinfo and the offset of
	// its int32_t pti_csw, as clang gives them on macOS 27.
	procPidTaskInfo = 4
	taskInfoSize    = 96
	cswOffset       = 80
	// <sys/proc_info.h>'s PROC_PIDTBSDINFO and the size of its struct proc_bsdinfo, as clang gives
	// it on macOS 27, and PROC_PPID_ONLY, by which proc_listpids lists one parent's children.
	procPidTBSDInfo = 3
	bsdInfoSize     = 136
	procPPIDOnly    = 6
	// <sys/wait.h>'s P_PID, waitid's idtype for the one process its id names, and the size of
	// <sys/signal.h>'s siginfo_t, as clang gives them on macOS 27.
	waitPID     = 1
	siginfoSize = 104
	// responsibleSymbol is the private function a process's responsible process is asked by.
	responsibleSymbol = "responsibility_get_pid_responsible_for_pid"
)

// symbol is the address of the C function name in any image loaded, as dlsym gives it: 0 is none.
func symbol(name string) uintptr {
	p, err := syscall.BytePtrFromString(name)
	if err != nil {
		return 0
	}
	// dlsym takes the name by address, which syscall has no wrapper for (G103), and gives no errno.
	r, _, _ := syscall6(dlsymAddr, rtldDefault, uintptr(unsafe.Pointer(p)), 0, 0, 0, 0) //nolint:errcheck,gosec // see above
	runtime.KeepAlive(p)
	return r
}

// footprint is pid's phys_footprint in bytes, by proc_pid_rusage, and whether it was read, the
// process gone, or the figure refused, as for another user's process.
func footprint(pid int) (int64, figureState) {
	info, state := rusage(pid)
	return int64(info[footprintOffset/8]), state //nolint:gosec // G115: a footprint is far below 2^63 bytes
}

// rusage is pid's struct rusage_info_v4, by proc_pid_rusage, as 8-byte words, and whether it was
// read, the process gone, or the struct refused, as another user's is to a caller not root: all
// zero but where read.
func rusage(pid int) ([rusageV4Size / 8]uint64, figureState) {
	var info [rusageV4Size / 8]uint64
	// proc_pid_rusage fills the struct by its address (G103); it gives -1 as a C int, which
	// syscall6 reads as an error by its low 32 bits, as sysctlInto relies on. Its errno is not what
	// this reads: a failure is told by whether the process is still there.
	r, _, _ := syscall6(rusageAddr, uintptr(pid), rusageInfoV4, uintptr(unsafe.Pointer(&info)), 0, 0, 0) //nolint:errcheck,gosec // see above
	switch {
	case int32(r) == 0: //nolint:gosec // G115: the C int proc_pid_rusage gives
		return info, figureRead
	case errors.Is(signalPid(syscall.Kill, pid, 0), syscall.ESRCH):
		return [rusageV4Size / 8]uint64{}, figureGone
	}
	return [rusageV4Size / 8]uint64{}, figureUnread
}

// taskInfo is pid's struct proc_taskinfo, by proc_pidinfo's PROC_PIDTASKINFO, as 4-byte words, and
// whether it was read, the process gone, or the struct refused: all zero but where read.
func taskInfo(pid int) ([taskInfoSize / 4]int32, figureState) {
	var info [taskInfoSize / 4]int32
	// proc_pidinfo fills the struct by its address (G103) and gives the bytes it wrote as a C int, 0
	// or less on a failure, whose errno is not read: a failure is told by whether the process is
	// still there, as rusage tells one.
	r, _, _ := syscall6(pidInfoAddr, uintptr(pid), procPidTaskInfo, 0, uintptr(unsafe.Pointer(&info)), taskInfoSize, 0) //nolint:errcheck,gosec // see above
	switch {
	case int32(r) == taskInfoSize: //nolint:gosec // G115: the C int proc_pidinfo gives
		return info, figureRead
	case errors.Is(signalPid(syscall.Kill, pid, 0), syscall.ESRCH):
		return [taskInfoSize / 4]int32{}, figureGone
	}
	return [taskInfoSize / 4]int32{}, figureUnread
}

// bsdInfo is <sys/proc_info.h>'s struct proc_bsdinfo, its fields at the offsets clang gives them on
// macOS 27, those not read left blank.
type bsdInfo struct {
	_         [16]byte
	ppid      uint32 // pbi_ppid, at 16
	_         [44]byte
	name      [32]byte // pbi_name, at 64
	_         [4]byte
	pgid      uint32 // pbi_pgid, at 100
	_         [16]byte
	startSec  uint64 // pbi_start_tvsec, at 120
	startUsec uint64 // pbi_start_tvusec, at 128
}

// bsdInfoOf is pid's struct proc_bsdinfo, by proc_pidinfo's PROC_PIDTBSDINFO, and whether it was read,
// the process gone, or the struct refused, as another user's is to a caller not root: all zero but
// where read.
func bsdInfoOf(pid int) (bsdInfo, figureState) {
	var info bsdInfo
	// As taskInfo's call, but for the 1, which asks for a process that ended and is not yet reaped too.
	r, _, _ := syscall6(pidInfoAddr, uintptr(pid), procPidTBSDInfo, 1, uintptr(unsafe.Pointer(&info)), bsdInfoSize, 0) //nolint:errcheck,gosec // see above
	switch {
	case int32(r) == bsdInfoSize: //nolint:gosec // G115: the C int proc_pidinfo gives
		return info, figureRead
	case errors.Is(signalPid(syscall.Kill, pid, 0), syscall.ESRCH):
		return bsdInfo{}, figureGone
	}
	return bsdInfo{}, figureUnread
}

// childPids is the pids of ppid's direct children, one that ended and is not yet reaped among them, by
// proc_listpids. That gives 0 both for no child and for a list macOS refuses, as in a sandbox that
// denies process-info-listpids, so its size is asked first: room for every process of the system and
// some more, and 0 only where the list is refused. A list that fills its buffer may have been cut
// short, and is asked for again, the size anew.
func childPids(ppid int) ([]int, error) {
	for {
		// proc_listpids fills the buffer by its address (G103) and gives the bytes it wrote as a C
		// int, or with no buffer the bytes to make room for.
		r, _, _ := syscall6(listPidsAddr, procPPIDOnly, uintptr(ppid), 0, 0, 0, 0) //nolint:errcheck // it gives 0, never an errno, where it is refused
		room := int(int32(r)) / 4                                                  //nolint:gosec // G115: the C int proc_listpids gives
		if room <= 0 {
			return nil, fmt.Errorf("proc: macOS gave no list of process %d's children, as in a sandbox that denies it: %w", ppid, os.ErrPermission)
		}
		buf := make([]int32, room)
		r, _, _ = syscall6(listPidsAddr, procPPIDOnly, uintptr(ppid), uintptr(unsafe.Pointer(&buf[0])), uintptr(room)*4, 0, 0) //nolint:errcheck,gosec // see above
		n := int(int32(r)) / 4                                                                                                 //nolint:gosec // G115: the C int proc_listpids gives
		if n >= room {
			continue
		}
		pids := make([]int, 0, max(n, 0))
		for _, pid := range buf[:max(n, 0)] {
			pids = append(pids, int(pid))
		}
		return pids, nil
	}
}

// sysctlInto is sysctl(3) of the name mib into buf, whose size in bytes is *n, which it sets to the
// bytes it wrote; with buf nil, it is the probe, which sets *n to the bytes a listing would need. It
// gives the call's errno, 0 where it succeeded.
func sysctlInto(mib []int32, buf unsafe.Pointer, n *uintptr) syscall.Errno {
	// sysctl takes its name, its buffer and its size by address (G103).
	_, _, errno := syscall6(sysctlAddr, uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)), uintptr(buf), uintptr(unsafe.Pointer(n)), 0, 0) //nolint:gosec // see above
	return errno
}

// waitidNow is waitid(2) of the child pid, exited or not, which it neither waits for nor reaps. It
// gives the call's errno, 0 where pid is an unreaped child of this process.
func waitidNow(pid int) syscall.Errno {
	var info [siginfoSize / 8]uint64
	// waitid fills the siginfo by its address (G103), which nothing here reads.
	_, _, errno := syscall6(waitidAddr, waitPID, uintptr(pid), uintptr(unsafe.Pointer(&info)), syscall.WEXITED|syscall.WNOHANG|syscall.WNOWAIT, 0, 0) //nolint:gosec // see above
	return errno
}

// pidPath is the path of the file pid execs, by proc_pidpath, and whether macOS gave one.
func pidPath(pid int) (string, bool) {
	var buf [pidPathMax]byte
	// proc_pidpath writes the path into buf by its address (G103) and gives its length as a C int,
	// 0 on a failure, whose errno is not read.
	r, _, _ := syscall6(pidPathAddr, uintptr(pid), uintptr(unsafe.Pointer(&buf[0])), pidPathMax, 0, 0, 0) //nolint:errcheck,gosec // see above
	n := int(int32(r))                                                                                    //nolint:gosec // G115: the C int proc_pidpath gives
	if n <= 0 || n > pidPathMax {
		return "", false
	}
	return string(buf[:n]), true
}

// responsibleFor is pid's responsible process, by the private function, and whether macOS gave
// one: none where the function is missing or refuses pid.
func responsibleFor(pid int) (int, bool) {
	fn := responsible()
	if fn == 0 {
		return 0, false
	}
	r, _, _ := syscall6(fn, uintptr(pid), 0, 0, 0, 0, 0) //nolint:errcheck // it gives -1, never an errno, for a pid it has no answer for
	who := int(int32(r))                                 //nolint:gosec // G115: the pid_t it gives
	return who, who > 0
}

// responsible is the private function's address, looked up once: 0 where macOS has none.
var responsible = sync.OnceValue(func() uintptr { return symbol(responsibleSymbol) }) //nolint:gochecknoglobals // a lookup made once per process

// init is the shim of a Disclaim run and of a PriorityLow one, in a process started with
// disclaimMark as its argv[0]; it returns at once in every other. Go gives a start no hook between
// its fork and its exec, so the shim is the caller's own binary, started with no environment, and
// becomes the program before main. Whoever execs a binary chooses its argv[0], so in a set-user-id
// or set-group-id binary the shim starts nothing (disclaimShim). A shim that starts nothing exits
// 127 and writes which step it could not take, and the errno, to the descriptor it reports on
// (shimReport), or for an older version's mode word a line of text to that version's (oldMode). Where
// it knows no such descriptor, as in a process Run did not start, it writes nothing at all, to its
// stderr neither, and Run reads the empty report as a start that failed. It reads the program's
// environment from a descriptor of its own (readEnv), never from its argv.
func init() { //nolint:gochecknoinits // the shim runs before main, in the caller's own binary
	if len(os.Args) > 5 && os.Args[0] == disclaimMark {
		fd, step, err := disclaimShim(syscall.Exec, readEnv, nice{syscall.Getpriority, syscall.Setpriority}, signal.Ignore, idsSet(), os.Args[1:]) //nolint:forbidigo // the shim's exec of no path, which puts back the open-file limit (disclaimExec)
		if fd != noReportFd {
			_, _ = syscall.Write(fd, shimReport(os.Args[1], step, err)) //nolint:errcheck // a report not written is an empty one, which Run refuses too
		}
		os.Exit(127) //nolint:forbidigo // the shim is its own main, and a start it could not make ends it before the program
	}
}

// noReportFd is the descriptor of a shim that knows none to report on, and so writes nothing.
const noReportFd = -1

// idsSet is whether this process's effective ids are not its real ones, as a set-user-id or
// set-group-id binary's: its shim starts nothing (disclaimShim), so priorityRefused refuses first.
func idsSet() bool {
	return syscall.Getuid() != syscall.Geteuid() || syscall.Getgid() != syscall.Getegid()
}

// nice is the shim's read and write of its own nice: getpriority and setpriority, or a test's.
type nice struct {
	get func(which, who int) (int, error)
	set func(which, who, prio int) error
}

// lower sets this process's nice to lowNice of its own, and reads it back. A read that fails, as
// getpriority's of a nice of -1 can with a stale errno, is an error: the program is then started at
// no priority, never at the caller's.
func (n nice) lower() error {
	was, err := n.get(syscall.PRIO_PROCESS, 0)
	if err != nil {
		return fmt.Errorf("its nice could not be read: %w", err)
	}
	want := lowNice(was)
	if err := n.set(syscall.PRIO_PROCESS, 0, want); err != nil {
		return fmt.Errorf("its nice could not be set to %d: %w", want, err)
	}
	got, err := n.get(syscall.PRIO_PROCESS, 0)
	if err != nil {
		return fmt.Errorf("its nice, set to %d, could not be read back: %w", want, err)
	}
	if got != want {
		return fmt.Errorf("its nice, set to %d, reads %d", want, got)
	}
	return nil
}

// disclaimShim reads the shim's argv, as disclaimed wrote it, and the program's environment by
// env from the descriptor after the program's, lowers the shim's nice by n where its mode says,
// ignores by ignore the signals its caller ignores (ignoredOf), and execs the program by
// disclaimExec. Where setID, the process's ids not its real ones, it execs nothing and reads none
// of its argv: no value in it came from a parent that ran Run, and a descriptor it named could be
// one an earlier init of the binary opened. It returns only when the exec did not happen, with the
// descriptor its report goes to, the step it could not take and why: that descriptor is the one after
// the environment's, 2 for an older version's word that lowers no nice (oldMode), or noReportFd where
// the argv names no mode or no count of descriptors, or where setID.
func disclaimShim(exec func(argv0 string, argv, envv []string) error, env func(fd int) ([]string, error), n nice, ignore func(...os.Signal), setID bool, args []string) (int, byte, error) {
	if setID {
		return noReportFd, stepArgv, errors.New("the shim starts nothing in a set-user-id or set-group-id process")
	}
	disclaim, low, ok := modeOf(args[0])
	if !ok {
		return noReportFd, stepArgv, errors.New("the shim's argv is not one Run wrote")
	}
	files, err := strconv.Atoi(args[2])
	if err != nil || files < 3 || files > math.MaxInt32-1 {
		return noReportFd, stepArgv, errors.New("the shim's argv is not one Run wrote")
	}
	report, old := files+1, oldMode(args[0])
	if old && !low {
		report = 2 // that version's Run hands such a shim no descriptor to report on
	}
	ignored, ok := ignoredOf(args[1])
	argc, err := strconv.Atoi(args[3])
	if !ok || err != nil || argc < 1 || argc != len(args)-4 {
		return report, stepArgv, errors.New("the shim's argv is not one Run wrote")
	}
	envv, err := env(files)
	if err != nil {
		return report, stepEnv, err
	}
	if low {
		if err := n.lower(); err != nil {
			return report, stepNice, err
		}
	}
	if len(ignored) > 0 { // signal.Ignore of none ignores every signal
		ignore(ignored...)
	}
	ready := func() error {
		if old { // that version's Run reads any byte as a start that failed
			return nil
		}
		if _, err := syscall.Write(report, []byte{shimReady}); err != nil {
			return fmt.Errorf("the shim's report: %w", err)
		}
		return nil
	}
	step, err := disclaimExec(exec, ready, files, disclaim, args[4:], envv)
	return report, step, err
}

// ignoredOf is the signals the shim's argv word names, as ignoredWord wrote it; ok is false for
// any other word: one not a decimal of 32 bits, or naming no signal (bit 0), SIGKILL or SIGSTOP.
func ignoredOf(word string) (sigs []os.Signal, ok bool) {
	bits, err := strconv.ParseUint(word, 10, 32)
	if err != nil || bits&(1|1<<syscall.SIGKILL|1<<syscall.SIGSTOP) != 0 {
		return nil, false
	}
	for n := range signalWords {
		if bits&(1<<n) != 0 {
			sigs = append(sigs, n)
		}
	}
	return sigs, true
}

// envMax is the most of an environment the shim reads, as envStream writes it: macOS takes no more
// argv and environment together in an exec (ARG_MAX).
const envMax = 1 << 20

// readEnv is the environment the shim reads from fd, as envStream wrote it, to the pipe's end.
func readEnv(fd int) ([]string, error) {
	f := os.NewFile(uintptr(fd), "the shim's environment")
	if f == nil {
		return nil, errors.New("the shim has no environment to read")
	}
	b, err := io.ReadAll(io.LimitReader(f, envMax+1))
	_ = f.Close() //nolint:errcheck // read to its end or as far as it could be; the exec closes it in any case
	if err != nil {
		return nil, fmt.Errorf("its environment could not be read: %w", err)
	}
	return envFrom(b)
}

// envFrom is the environment in b, as envStream wrote it: its count, then each entry, each ended by
// a NUL. A stream cut short, with more than it counts, or past envMax is refused, so the program
// never starts with part of its environment.
func envFrom(b []byte) ([]string, error) {
	bad := errors.New("its environment is not one Run wrote")
	if len(b) > envMax || len(b) == 0 || b[len(b)-1] != 0 {
		return nil, bad
	}
	fields := strings.Split(string(b[:len(b)-1]), "\x00")
	count, err := strconv.Atoi(fields[0])
	if err != nil || count != len(fields)-1 {
		return nil, bad
	}
	return fields[1:], nil
}

// The letters of the mode words of v0.36.0 to v0.50.0, in modeDisclaim's and modeLow's place. A caller
// of those versions that still runs once its file was replaced by this one starts this shim.
const (
	oldDisclaim = "d"
	oldLow      = "l"
)

// oldMode is whether word is a mode word of v0.36.0 to v0.50.0, which the shim serves as theirs did: it
// starts the program and writes no shimReady, and it writes a step it could not take as a line of text,
// to the descriptor after the environment's where the word has oldLow, and to its stderr where not. An
// argv of a version before v0.36.0 begins with a count, no mode word, and is refused.
func oldMode(word string) bool {
	return word == oldDisclaim || word == oldLow || word == oldDisclaim+oldLow
}

// modeOf is what the shim's mode word asks: the disclaim, the lowered nice, or both, in shimMode's
// order, in this version's letters or in the older ones (oldMode); ok is false for any other word, the
// empty one and one of both versions' letters included.
func modeOf(word string) (disclaim, low, ok bool) {
	switch word {
	case modeDisclaim, oldDisclaim:
		return true, false, true
	case modeLow, oldLow:
		return false, true, true
	case modeDisclaim + modeLow, oldDisclaim + oldLow:
		return true, true, true
	}
	return false, false, false
}

// disclaimExec execs argv[0] with argv and env by posix_spawn and POSIX_SPAWN_SETEXEC, with the
// disclaim where disclaim is set, as spawnExec does in the sandbox block, but that the first files
// descriptors, from 0, reach the program, and with the disclaim the program is its own responsible
// process. Like spawnExec, it first puts back the open-file limit by an exec of no path. Last before
// the program's exec it calls ready, which tells Run so, but not a Run of an older version (oldMode);
// the descriptor that tells it is above the first files, so the exec closes it. It returns only when
// the exec did not happen, with the step it could not take and why.
func disclaimExec(exec func(argv0 string, argv, envv []string) error, ready func() error, files int, disclaim bool, argv, env []string) (byte, error) {
	if err := exec("", nil, nil); !errors.Is(err, syscall.ENOENT) {
		return stepLimit, errors.New("the open-file limit this process started with could not be put back")
	}
	setDisclaim := uintptr(0)
	if disclaim {
		if setDisclaim = symbol(disclaimSymbol); setDisclaim == 0 {
			return stepDisclaim, errDisclaimGone
		}
	}
	path, err := syscall.BytePtrFromString(argv[0])
	if err != nil {
		return stepStart, fmt.Errorf("the program's path: %w", err)
	}
	argvp, err := syscall.SlicePtrFromStrings(argv)
	if err != nil {
		return stepStart, fmt.Errorf("the program's argv: %w", err)
	}
	envp, err := syscall.SlicePtrFromStrings(env)
	if err != nil {
		return stepStart, fmt.Errorf("the program's environment: %w", err)
	}
	// As in spawnExec: each call takes its argument by address (G103) and gives its error as its
	// result, never by errno; attr and actions are pointers libc fills.
	var attr, actions uintptr
	if r, _, _ := syscall6(attrInitAddr, uintptr(unsafe.Pointer(&attr)), 0, 0, 0, 0, 0); r != 0 { //nolint:errcheck,gosec // see above
		return stepStart, fmt.Errorf("the spawn's attributes: %w", syscall.Errno(r))
	}
	defer syscall6(attrDestroyAddr, uintptr(unsafe.Pointer(&attr)), 0, 0, 0, 0, 0)                      //nolint:errcheck,gosec // see above
	if r, _, _ := syscall6(actionsInitAddr, uintptr(unsafe.Pointer(&actions)), 0, 0, 0, 0, 0); r != 0 { //nolint:errcheck,gosec // see above
		return stepStart, fmt.Errorf("the spawn's file actions: %w", syscall.Errno(r))
	}
	defer syscall6(actionsDestroyAddr, uintptr(unsafe.Pointer(&actions)), 0, 0, 0, 0, 0)                                          //nolint:errcheck,gosec // see above
	if r, _, _ := syscall6(attrFlagsAddr, uintptr(unsafe.Pointer(&attr)), spawnSetExec|spawnCloexecDefault, 0, 0, 0, 0); r != 0 { //nolint:errcheck,gosec // see above
		return stepStart, fmt.Errorf("the spawn's flags: %w", syscall.Errno(r))
	}
	if disclaim {
		if r, _, _ := syscall6(setDisclaim, uintptr(unsafe.Pointer(&attr)), 1, 0, 0, 0, 0); r != 0 { //nolint:errcheck,gosec // see above
			return stepDisclaim, fmt.Errorf("the spawn's disclaim could not be set: %w", syscall.Errno(r))
		}
	}
	for fd := range uintptr(files) {
		if r, _, _ := syscall6(actionsInheritAddr, uintptr(unsafe.Pointer(&actions)), fd, 0, 0, 0, 0); r != 0 { //nolint:errcheck,gosec // see above
			return stepStart, fmt.Errorf("descriptor %d for the program: %w", fd, syscall.Errno(r))
		}
	}
	if err := ready(); err != nil {
		return stepStart, err
	}
	beforeExec()
	r, _, _ := rawSyscall6(spawnAddr, 0, uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&actions)), uintptr(unsafe.Pointer(&attr)), uintptr(unsafe.Pointer(&argvp[0])), uintptr(unsafe.Pointer(&envp[0]))) //nolint:errcheck,gosec // see above
	afterExec()
	return stepStart, fmt.Errorf("the program's exec: %w", syscall.Errno(r))
}
