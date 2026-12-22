//go:build linux || darwin

package sandbox

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall" //nolint:depguard // arch.ports.23: the actor asks and ends processes by pid through kill(2), and starts one in a session of its own, as the programs the block holds do
	"time"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: the caller makes its descriptors by F_DUPFD at fixed numbers, and the actor reads a session by getsid(2), in x/sys alone
)

// signalsCaller is the first argument that makes the test binary the caller of a block, in a
// process of its own, which the block is set on: a call, a report, a program and its arguments.
const signalsCaller = "sandbox-signals-caller"

// The calls the caller makes: each block by its function's name, and RunSignals after it made
// keptFD and markedFD, and after it marked its stderr close-on-exec as well.
const (
	callSignals   = "RunSignals"
	callRun       = "Run"
	callHolding   = "RunHolding"
	callHandsOn   = "RunSignals with descriptors"
	callMarkedErr = "RunSignals with descriptors and stderr marked"
)

// signalsNoBlock is the caller's exit when the program did not run for ErrNoBlock, and childFailed
// its exit for any other error.
const signalsNoBlock = 5

// The descriptors the caller makes of the file report+".in": one a plain exec hands on, and one
// marked close-on-exec. Both are above any the runtime or the system sandbox opens for itself.
const (
	keptFD   = 60
	markedFD = 70
)

// signalsActor is the first argument that makes the test binary the program behind the block: an
// act, and what it acts on.
const signalsActor = "sandbox-signals-actor"

// The actor's exits when its act is not done: refused with EPERM, and any other failure, which it
// writes to stdout.
const (
	actDenied = 1
	actFailed = 4
)

// signalsChild is the exit of the test binary as the caller or the actor, when args, the process's
// arguments after its name, name one.
func signalsChild(args []string) (int, bool) {
	switch {
	case len(args) >= 4 && args[0] == signalsCaller:
		return signalsCalled(args[1], args[2], args[3], args[4:]), true
	case len(args) >= 2 && args[0] == signalsActor:
		// One file for each stream, kept to the end: a file the collector takes closes its descriptor.
		std := streamFiles{os.NewFile(0, "stdin"), os.NewFile(1, "stdout"), os.NewFile(2, "stderr")}
		defer runtime.KeepAlive(std)
		err := acted(std, args[1], args[2:])
		if err == nil {
			return 0, true
		}
		_, _ = fmt.Fprintln(std.out, err)
		if errors.Is(err, unix.EPERM) {
			return actDenied, true
		}
		return actFailed, true
	}
	return 0, false
}

// signalsCalled makes call with prog and args, and returns only when prog did not run: why is
// written to the report.
func signalsCalled(call, report, prog string, args []string) int {
	var err error
	switch call {
	case callSignals:
		err = RunSignals(prog, args, os.Environ())
	case callRun:
		err = Run(prog, args, os.Environ())
	case callHolding:
		err = RunHolding(Folders{ReadWrite: []string{filepath.Dir(report)}, ReadOnly: []string{filepath.Dir(prog)}}, prog, args, os.Environ())
	case callHandsOn, callMarkedErr:
		if err = makeDescriptors(report + ".in"); err != nil {
			break
		}
		if call == callMarkedErr {
			syscall.CloseOnExec(2)
		}
		err = RunSignals(prog, args, os.Environ())
	default:
		err = fmt.Errorf("no call %q", call)
	}
	_ = os.WriteFile(report, fmt.Append(nil, err), 0o600)
	if errors.Is(err, ErrNoBlock) {
		return signalsNoBlock
	}
	return childFailed
}

// makeDescriptors opens path twice, as keptFD with no mark and as markedFD marked close-on-exec.
func makeDescriptors(path string) error {
	for want, how := range map[int]int{keptFD: unix.F_DUPFD, markedFD: unix.F_DUPFD_CLOEXEC} {
		f, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("the file the descriptors are made of: %w", err)
		}
		got, err := unix.FcntlInt(f.Fd(), how, want)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("descriptor %d was taken, and the file is %d", want, got)
		}
	}
	return nil
}

// streamFiles are the actor's standard streams.
type streamFiles struct{ in, out, err *os.File }

// acted does the act the actor is asked for, and says what it saw on its stdout.
func acted(std streamFiles, act string, on []string) error {
	switch {
	case act == "signal0" && len(on) == 1:
		return asked(on[0])
	case act == "ends" && len(on) == 0:
		return endsItsOwn(std)
	case act == "leads" && len(on) == 0:
		// The grandchild, in a session of its own, with this process's streams.
		p, err := startActor("waits", true, std)
		if err != nil {
			return err
		}
		return killed(p)
	case act == "waits" && len(on) == 0:
		// The pid, once this process runs, then the end of stdin, which its starter holds open.
		if _, err := fmt.Fprintln(std.out, os.Getpid()); err != nil {
			return fmt.Errorf("saying its pid: %w", err)
		}
		if _, err := io.Copy(io.Discard, std.in); err != nil {
			return fmt.Errorf("waiting on stdin: %w", err)
		}
		return nil
	case act == "reaches" && len(on) == 2:
		return reaches(std.out, on[0], on[1])
	case act == "descriptors" && len(on) == 0:
		return tellsDescriptors(std)
	case act == "writes" && len(on) == 1:
		if err := os.WriteFile(on[0], []byte("the program ran\n"), 0o600); err != nil {
			return fmt.Errorf("the file that says it ran: %w", err)
		}
		return nil
	}
	return fmt.Errorf("no act %q on %q", act, on)
}

// onePid is the pid s writes, or an error for one below 2, which kill(2) takes for a group, for
// every process, or for init.
func onePid(s string) (int, error) {
	pid, err := strconv.Atoi(strings.TrimSpace(s))
	if err == nil && pid < 2 {
		err = fmt.Errorf("the pid %d names no one process a row may signal", pid)
	}
	return pid, err
}

// asked sends signal 0 to the process s names: the kernel checks the right to signal it and
// delivers nothing.
func asked(s string) error {
	pid, err := onePid(s)
	if err != nil {
		return err
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return fmt.Errorf("signal 0 to %d: %w", pid, err)
	}
	return nil
}

// startActor starts the test binary as the actor of act, in a session of its own when apart, with
// std as its streams.
func startActor(act string, apart bool, std streamFiles) (*os.Process, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("the test binary's path: %w", err)
	}
	attr := &os.ProcAttr{Files: []*os.File{std.in, std.out, std.err}, Sys: &syscall.SysProcAttr{Setsid: apart}}
	p, err := os.StartProcess(self, []string{self, signalsActor, act}, attr) //nolint:forbidigo // the program behind the block starts the processes it then ends
	if err != nil {
		return nil, fmt.Errorf("the actor that %s: %w", act, err)
	}
	return p, nil
}

// killed is nil when p, once waited for, was ended by SIGKILL.
func killed(p *os.Process) error {
	st, err := p.Wait()
	if err != nil {
		return fmt.Errorf("waiting for a process that was to be killed: %w", err)
	}
	if ws, ok := st.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() || ws.Signal() != syscall.SIGKILL {
		return fmt.Errorf("a process that was to be killed ended with %v", st)
	}
	return nil
}

// endsItsOwn ends a grandchild in a session of its own, by its pid, and then a child. Each waits on
// a pipe this process holds open, so each is there to be ended, and ends by itself if this process
// goes first. The grandchild's own parent reaps it, so its pid is no other process's when it is
// signalled.
func endsItsOwn(std streamFiles) error {
	hold, held, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("the pipe each waits on: %w", err)
	}
	defer func() { _ = held.Close() }()
	said, says, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("the pipe the grandchild says its pid on: %w", err)
	}
	leader, err := startActor("leads", false, streamFiles{hold, says, std.err})
	if err = errors.Join(err, says.Close()); err != nil {
		return err
	}
	line, err := bufio.NewReader(said).ReadString('\n')
	if err != nil {
		return fmt.Errorf("the grandchild gave no pid: %w", err)
	}
	pid, err := onePid(line)
	if err != nil {
		return err
	}
	sid, err := unix.Getsid(pid)
	if err != nil {
		return fmt.Errorf("the grandchild's session: %w", err)
	}
	if sid != pid {
		return fmt.Errorf("the grandchild %d is in session %d, want one of its own", pid, sid)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		return fmt.Errorf("the grandchild in its own session: %w", err)
	}
	st, err := leader.Wait()
	if err != nil {
		return fmt.Errorf("waiting for the grandchild's parent: %w", err)
	}
	if !st.Success() {
		return fmt.Errorf("the grandchild's parent ended with %v, want it to have seen the grandchild killed", st)
	}
	child, err := startActor("waits", false, streamFiles{hold, std.out, std.err})
	if err != nil {
		return err
	}
	if err := child.Signal(os.Kill); err != nil {
		return fmt.Errorf("the child: %w", err)
	}
	if err := killed(child); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(std.out, "ended both"); err != nil {
		return fmt.Errorf("saying both ended: %w", err)
	}
	return nil
}

// reaches dials addr, on loopback, reads what it is sent, writes it to path, reads it back and says
// it.
func reaches(out io.Writer, addr, path string) error {
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("the loopback dial: %w", err)
	}
	sent, err := io.ReadAll(c)
	if err = errors.Join(err, c.Close()); err != nil {
		return err
	}
	if err := os.WriteFile(path, sent, 0o600); err != nil {
		return fmt.Errorf("the file written: %w", err)
	}
	back, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("the file read back: %w", err)
	}
	if _, err := out.Write(back); err != nil {
		return fmt.Errorf("saying what the file holds: %w", err)
	}
	return nil
}

// tellsDescriptors says what keptFD and stdin hold and whether markedFD is there, and writes a line
// to stderr.
func tellsDescriptors(std streamFiles) error {
	read := func(f *os.File) string {
		b := make([]byte, 64)
		n, err := f.Read(b)
		if err != nil {
			return err.Error()
		}
		return strings.TrimSpace(string(b[:n]))
	}
	marked := "there"
	if _, err := unix.FcntlInt(markedFD, unix.F_GETFD, 0); errors.Is(err, unix.EBADF) {
		marked = "gone"
	}
	_, _ = std.err.WriteString("by stderr\n")
	if _, err := fmt.Fprintf(std.out, "kept: %s; marked: %s; stdin: %s\n", read(os.NewFile(keptFD, "kept")), marked, read(std.in)); err != nil {
		return fmt.Errorf("saying what the descriptors hold: %w", err)
	}
	return nil
}
