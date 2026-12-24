//go:build windows

package proc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a program is made in its jobs by CreateProcess's job list, which x/sys alone calls
)

// procThreadAttributeJobList is PROC_THREAD_ATTRIBUTE_JOB_LIST of winbase.h,
// ProcThreadAttributeValue(13, FALSE, TRUE, FALSE), which x/sys does not name: the jobs CreateProcess
// makes a process in, in the order given, before its first instruction runs.
const procThreadAttributeJobList = 0x0002000D

// jobListSince is the oldest Windows whose CreateProcess takes a job list, by its major version:
// Windows 10 and Windows Server 2016, both version 10.0, as Microsoft's documentation of
// UpdateProcThreadAttribute says of PROC_THREAD_ATTRIBUTE_JOB_LIST.
const jobListSince = 10

// oldWindows is the refusal of every start on a Windows older than jobListSince, where no program is
// made in its job, or nil.
func oldWindows() error { return olderThanJobList(windows.RtlGetVersion().MajorVersion) }

// olderThanJobList is oldWindows for a Windows of major version major.
func olderThanJobList(major uint32) error {
	if major >= jobListSince {
		return nil
	}
	return notHeld{fmt.Errorf("%w: this Windows is version %d, and a program is made in its job only from Windows 10 and Windows Server 2016 on, so none is started: %w", errRefused, major, errors.ErrUnsupported)}
}

// errEnvNUL is exec's error for an environment with a NUL in it, which exec gives from Start.
var errEnvNUL = errors.New("exec: environment variable contains NUL")

// born starts cmd as exec's Start would, but makes its program in each of jobs, in that order, by
// CreateProcess's job list, so it runs no instruction outside them: a caller killed at any point of
// the start leaves no process outside a job, and one whose jobs end what is in them when their last
// handle closes, as the caller's dying closes it, leaves no process at all. It gives the program's
// Leader, which holds the handle CreateProcess returned, and sets cmd.Process, opened by the
// program's pid while that handle keeps the pid its own; cmd's Wait is never called.
//
// What exec passes, born passes: cmd.Path, made absolute under cmd.Dir as Go's StartProcess makes it,
// and started as named, a program file unstartable has read; cmd.Args, each escaped and joined as
// Go's StartProcess joins them, cmd.Path alone where there are none; cmd's environment, as
// cmd.Environ gives it, sorted by name; cmd.Dir; cmd.SysProcAttr's CreationFlags and
// AdditionalInheritedHandles; and the three streams, each a file or nil, nil being the null device and
// a Stderr that is Stdout's file the same handle. A stream that is a nil *os.File, as os.Stdin is in
// a process with none, is no handle: exec would hand the program a handle of this process in its
// place. What go-proc never sets is refused, not dropped: ExtraFiles, which Run moves to the handles
// inherited, a stream that is no file, and every other field of SysProcAttr. An error from
// CreateProcess is an *os.PathError, as exec's is.
func born(cmd *process, jobs ...windows.Handle) (*Leader, error) {
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	if slices.ContainsFunc(cmd.Env, func(kv string) bool { return strings.IndexByte(kv, 0) >= 0 }) {
		return nil, errEnvNUL
	}
	sys := cmd.SysProcAttr
	if sys == nil {
		sys = &syscall.SysProcAttr{}
	}
	if err := unborn(cmd, sys); err != nil {
		return nil, err
	}
	files, opened, err := stdio(cmd)
	var pid uint32
	var h windows.Handle
	if err == nil {
		b := birth{path: cmd.Path, args: cmd.Args, dir: cmd.Dir, env: cmd.Environ(), files: files, sys: sys, jobs: jobs}
		if filepath.Base(b.path) == b.path {
			b.path = "." + string(filepath.Separator) + b.path // as exec's Start names a program in the folder
		}
		if len(b.args) == 0 {
			b.args = []string{cmd.Path}
		}
		if pid, h, err = b.create(); err != nil {
			err = &os.PathError{Op: "fork/exec", Path: b.path, Err: err}
		}
	}
	for _, f := range opened {
		err = errors.Join(err, f.Close()) // the null device, opened for this start alone
	}
	var p *os.Process
	if err == nil {
		if p, err = os.FindProcess(int(pid)); err != nil {
			err = fmt.Errorf("proc: opening the program %d it started: %w", pid, err)
		}
	}
	if err != nil {
		if h != 0 { // made, and then a close or the opening failed: it is ended, so nothing runs unknown
			err = errors.Join(err, os.NewSyscallError("TerminateProcess", windows.TerminateProcess(h, 1)), windows.CloseHandle(h))
		}
		return nil, err
	}
	cmd.Process = p
	return newLeader(p, h, windows.CloseHandle), nil
}

// programErrnos are the errors of a CreateProcess that are the program's own (ErrNotStarted).
// ERROR_ACCESS_DENIED is not one: a job that refuses the program gives it too, and nothing tells the
// two apart.
func programErrnos() []syscall.Errno {
	return []syscall.Errno{
		windows.ERROR_FILE_NOT_FOUND, windows.ERROR_PATH_NOT_FOUND, windows.ERROR_SHARING_VIOLATION, windows.ERROR_BAD_NETPATH,
		windows.ERROR_INVALID_NAME, windows.ERROR_BAD_EXE_FORMAT, windows.ERROR_EXE_MACHINE_TYPE_MISMATCH, windows.ERROR_DIRECTORY,
	}
}

// programStep is true: born's CreateProcess is one step, and no shim starts a program here.
func programStep(*process) bool { return true }

// unborn is why born refuses cmd, whose SysProcAttr is sys, or nil: what go-proc never sets.
func unborn(cmd *process, sys *syscall.SysProcAttr) error {
	if len(cmd.ExtraFiles) > 0 {
		return &os.PathError{Op: "fork/exec", Path: cmd.Path, Err: syscall.EWINDOWS} // as os refuses them here
	}
	if sys.HideWindow || sys.CmdLine != "" || sys.Token != 0 || sys.ProcessAttributes != nil || sys.ThreadAttributes != nil || sys.NoInheritHandles || sys.ParentProcess != 0 {
		return errors.New("proc: the program's SysProcAttr sets a field go-proc's start does not pass")
	}
	return nil
}

// stdio is the three streams of cmd as files, as exec's Start makes them, and the files it opened for
// them, which the caller closes once the program is made.
func stdio(cmd *process) (files [3]*os.File, opened []*os.File, err error) {
	open := func(flag int) (*os.File, error) {
		f, err := os.OpenFile(os.DevNull, flag, 0)
		if err == nil {
			opened = append(opened, f)
		}
		return f, err
	}
	file := func(stream any, name string, flag int) (*os.File, error) {
		switch s := stream.(type) {
		case nil:
			return open(flag)
		case *os.File:
			return s, nil
		}
		return nil, fmt.Errorf("proc: the program's %s is no file, and go-proc's start hands on files alone", name)
	}
	if files[0], err = file(cmd.Stdin, "stdin", os.O_RDONLY); err != nil {
		return files, opened, err
	}
	if files[1], err = file(cmd.Stdout, "stdout", os.O_WRONLY); err != nil {
		return files, opened, err
	}
	if f, ok := cmd.Stderr.(*os.File); ok && cmd.Stderr != nil && cmd.Stderr == cmd.Stdout {
		files[2] = f
		return files, opened, nil
	}
	files[2], err = file(cmd.Stderr, "stderr", os.O_WRONLY)
	return files, opened, err
}

// birth is what born makes a program from: its path, arguments, folder and environment, its three
// streams, the SysProcAttr whose flags and handles it passes, and the jobs it is made in.
type birth struct {
	path  string
	args  []string
	dir   string
	env   []string
	files [3]*os.File
	sys   *syscall.SysProcAttr
	jobs  []windows.Handle
}

// create makes the program at b.path, under b.dir, by CreateProcess, as Go's StartProcess makes it,
// but in each of b.jobs by the job list, and gives its pid and its handle; the thread's handle is
// closed. A handle given with an error is the program's, made: the caller ends it.
func (b birth) create() (pid uint32, h windows.Handle, err error) {
	t, err := b.texts()
	if err != nil {
		return 0, 0, err
	}
	fd, err := inheritable(b.files)
	defer func() {
		for _, d := range fd {
			if d != 0 {
				err = errors.Join(err, windows.CloseHandle(d)) // the program has its own once made
			}
		}
	}()
	if err != nil {
		return 0, 0, err
	}
	attrs, inherited, err := b.attributes(fd)
	if err != nil {
		return 0, 0, err
	}
	defer attrs.Delete()
	si := &windows.StartupInfoEx{}
	si.Cb = uint32(unsafe.Sizeof(*si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = fd[0], fd[1], fd[2]
	si.ProcThreadAttributeList = attrs.List()
	var pi windows.ProcessInformation
	flags := b.sys.CreationFlags | windows.CREATE_UNICODE_ENVIRONMENT | windows.EXTENDED_STARTUPINFO_PRESENT
	if err := windows.CreateProcess(t.name, t.line, nil, nil, len(inherited) > 0, flags, &t.block[0], t.folder, &si.StartupInfo, &pi); err != nil {
		return 0, 0, err
	}
	runtime.KeepAlive(b.files)
	runtime.KeepAlive(inherited)
	runtime.KeepAlive(b.jobs)
	return pi.ProcessId, pi.Process, windows.CloseHandle(pi.Thread)
}

// texts is a birth as CreateProcess reads it: the program's absolute name, its command line, nil
// where there are no arguments, its folder, nil for this process's, and its environment block.
type texts struct {
	name, line, folder *uint16
	block              []uint16
}

// texts is b as CreateProcess reads it.
func (b birth) texts() (texts, error) {
	var t texts
	path := b.path
	var err error
	if b.dir != "" {
		if path, err = underFolder(b.dir, path); err != nil {
			return t, err
		}
		if t.folder, err = windows.UTF16PtrFromString(b.dir); err != nil {
			return t, err
		}
	}
	if t.name, err = windows.UTF16PtrFromString(path); err != nil {
		return t, err
	}
	if cmdline := commandLine(b.args); cmdline != "" {
		if t.line, err = windows.UTF16PtrFromString(cmdline); err != nil {
			return t, err
		}
	}
	t.block, err = envBlock(b.env)
	return t, err
}

// inheritable is a handle of each of files that the program inherits, duplicated from the file's own,
// as Go's StartProcess makes them; 0 for a stream with no handle, as a nil *os.File, which is handed
// no handle. Those made before an error are given with it, for the caller to close.
func inheritable(files [3]*os.File) ([3]windows.Handle, error) {
	var fd [3]windows.Handle
	self := windows.CurrentProcess()
	for i, f := range files {
		if f == nil {
			continue
		}
		h := windows.Handle(f.Fd())
		if h == 0 || h == windows.InvalidHandle {
			continue
		}
		if err := windows.DuplicateHandle(self, h, self, &fd[i], 0, true, windows.DUPLICATE_SAME_ACCESS); err != nil {
			return fd, err
		}
	}
	return fd, nil
}

// attributes is the attribute list CreateProcess makes the program by: the handles it inherits, fd's
// and b.sys's AdditionalInheritedHandles, and b.jobs, the jobs it is made in. The handles are given,
// for the caller to keep alive until CreateProcess returns. A NULL handle in the list makes Windows
// read the whole list as empty, so none goes in.
func (b birth) attributes(fd [3]windows.Handle) (*windows.ProcThreadAttributeListContainer, []windows.Handle, error) {
	attrs, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return nil, nil, err
	}
	inherited := slices.Clone(fd[:])
	for _, h := range b.sys.AdditionalInheritedHandles {
		inherited = append(inherited, windows.Handle(h))
	}
	inherited = slices.DeleteFunc(inherited, func(h windows.Handle) bool { return h == 0 })
	if len(inherited) > 0 {
		err = attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&inherited[0]), uintptr(len(inherited))*unsafe.Sizeof(inherited[0])) //nolint:gosec // G103: the attribute takes the handles' array, by its address and size
	}
	if err == nil && len(b.jobs) > 0 {
		err = attrs.Update(procThreadAttributeJobList, unsafe.Pointer(&b.jobs[0]), uintptr(len(b.jobs))*unsafe.Sizeof(b.jobs[0])) //nolint:gosec // G103: the attribute takes the jobs' array, by its address and size
	}
	if err != nil {
		attrs.Delete()
		return nil, nil, err
	}
	return attrs, inherited, nil
}

// commandLine is args as Go's StartProcess joins them for CreateProcess: each escaped as
// CommandLineToArgvW reads it back, joined by spaces.
func commandLine(args []string) string {
	escaped := make([]string, len(args))
	for i, a := range args {
		escaped[i] = windows.EscapeArg(a)
	}
	return strings.Join(escaped, " ")
}

// envBlock is env as CreateProcess takes it, as Go's StartProcess makes it: sorted by name, ASCII
// letters without case, each entry ended by a NUL, and a NUL after the last; none is two NULs.
func envBlock(env []string) ([]uint16, error) {
	if len(env) == 0 {
		return []uint16{0, 0}, nil
	}
	key := func(kv string) string {
		name, _, ok := strings.Cut(kv, "=")
		if !ok {
			return ""
		}
		return strings.Map(func(r rune) rune {
			if 'a' <= r && r <= 'z' {
				return r - ('a' - 'A')
			}
			return r
		}, name)
	}
	env = slices.Clone(env)
	slices.SortStableFunc(env, func(a, b string) int { return strings.Compare(key(a), key(b)) })
	block := make([]uint16, 0, len(env)*32)
	for _, kv := range env {
		if strings.IndexByte(kv, 0) >= 0 {
			return nil, syscall.EINVAL
		}
		for _, r := range kv {
			block = utf16.AppendRune(block, r)
		}
		block = append(block, 0)
	}
	return append(block, 0), nil
}

// underFolder is path made absolute under dir, as Go's StartProcess makes it: CreateProcess finds a
// relative program from this process's folder, not the one the program runs in.
func underFolder(dir, p string) (string, error) {
	slash := func(c byte) bool { return c == '\\' || c == '/' }
	upper := func(c byte) byte {
		if 'a' <= c && c <= 'z' {
			return c - ('a' - 'A')
		}
		return c
	}
	folder := func() (string, error) {
		d, err := windows.FullPath(dir)
		if err != nil {
			return "", err
		}
		if len(d) > 2 && slash(d[0]) && slash(d[1]) {
			return "", syscall.EINVAL // a folder of the \\server\share form
		}
		return d, nil
	}
	switch {
	case p == "":
		return "", syscall.EINVAL
	case len(p) > 2 && slash(p[0]) && slash(p[1]):
		return p, nil // \\server\share\path
	case len(p) > 1 && p[1] == ':':
		switch {
		case len(p) == 2:
			return "", syscall.EINVAL
		case slash(p[2]):
			return p, nil
		}
		d, err := folder()
		if err != nil {
			return "", err
		}
		if upper(p[0]) == upper(d[0]) {
			return windows.FullPath(d + `\` + p[2:])
		}
		return windows.FullPath(p)
	}
	d, err := folder()
	if err != nil {
		return "", err
	}
	if slash(p[0]) {
		return windows.FullPath(d[:2] + p)
	}
	return windows.FullPath(d + `\` + p)
}
