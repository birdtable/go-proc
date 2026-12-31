//go:build windows

package proc

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"syscall"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the tests put what they start in a Job Object, by the calls Run makes its own with
)

// testsJob is the Job Object this test binary holds for the processes its tests start themselves,
// made the first time one is started: set to kill every process in it when its last handle closes.
// That handle is this process's own and is never closed here, so Windows closes it however the
// binary ends, by TerminateProcess too, and the job ends what the tests started, and their children
// with it.
var testsJob = sync.OnceValues(func() (windows.Handle, error) { return killingJob("tests' job", false) }) //nolint:gochecknoglobals // one job for the test binary's life, made once and closed by the process's own end

// startTestProcess starts c, a process a test starts itself, and is the one way the tests start
// one on Windows. In the test binary proper it goes through startInTestsJob. In a helper, the test
// binary run as a child program, it starts c plainly: the helper is already in the job of the
// process that started it, a run's job or the tests' job, and c inherits that job, so a killed test
// binary still takes it. A job of the helper's own would end c as soon as the helper exits, and a
// test that wants a run's job to end what its helper left would pass without seeing it.
func startTestProcess(c *process) error {
	if inHelper() {
		return c.Start()
	}
	return startInTestsJob(c)
}

// startInTestsJob starts c in the tests' job (startInJob).
func startInTestsJob(c *process) error {
	job, err := testsJob()
	if err != nil {
		return err
	}
	return startInJob(c, job)
}

// startInJob starts c suspended, puts it in job, and only then resumes it: c runs no instruction
// outside the job. A c that cannot be put in the job, or resumed, is killed and reaped before the
// error is given. Windows 8 and later nest jobs, so a run c makes inside it makes its own job,
// nested in this one.
func startInJob(c *process, job windows.Handle) error {
	if err := startSuspendedInJob(c, job); err != nil {
		return err
	}
	return onStarted(c, resumeProcess)
}

// startSuspendedInJob is startInJob without the resume: c is in job and has run no instruction.
func startSuspendedInJob(c *process, job windows.Handle) error {
	if c.SysProcAttr == nil {
		c.SysProcAttr = &syscall.SysProcAttr{}
	}
	c.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	if err := c.Start(); err != nil {
		return err
	}
	return onStarted(c, func(h windows.Handle) error { return windows.AssignProcessToJobObject(job, h) })
}

// onStarted calls do with the handle of c, a started process. A c that do fails for is killed and
// reaped before the error is given.
func onStarted(c *process, do func(windows.Handle) error) error {
	var held error
	if err := c.Process.WithHandle(func(h uintptr) { held = do(windows.Handle(h)) }); err != nil {
		held = err
	}
	if held != nil {
		killed := c.Process.Kill()
		_ = c.Wait() // reaped; its exit is the kill's
		return errors.Join(fmt.Errorf("putting the test's process %d in its job: %w", c.Process.Pid, held), killed)
	}
	return nil
}

// resumeProcess resumes h, a process started suspended, by one NtResumeProcess call on its handle.
// resume, the one Run's suspended starts use, finds the thread in a snapshot of every thread on the
// system, so a test that starts its children one at a time pays, for each, every thread of the ones
// before it: 1,000 children of one test, each a console program with a conhost, took the package
// past its 15 minutes on Windows.
func resumeProcess(h windows.Handle) error {
	r, _, _ := windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess").Call(uintptr(h))
	if r != 0 {
		return fmt.Errorf("NtResumeProcess: %w", windows.NTStatus(r))
	}
	return nil
}

// combinedOutput is c's CombinedOutput, with c started by startTestProcess. One buffer takes both
// streams, as CombinedOutput's does: os/exec writes to a Stdout and Stderr that are the same writer
// from one goroutine at a time.
func combinedOutput(c *process) ([]byte, error) {
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if err := startTestProcess(c); err != nil {
		return nil, err
	}
	err := c.Wait()
	return out.Bytes(), err
}
