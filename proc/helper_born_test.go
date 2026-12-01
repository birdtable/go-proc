//go:build windows

package proc

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: the helpers read the jobs they were made in, and their console, by the calls Windows makes and reads them with
)

// bornModes runs the helper modes of born's rows, and heldModes's, and says whether mode is one:
//
//   - in-job <name>...: writes, for each job named, its name, a space, and whether this process is in
//     it, "yes" or "no", as IsProcessInJob reads it, and a newline (inJobs).
//   - readback <arg>...: writes what it was started with, its arguments, folder, environment, stdin,
//     console and standard handles, to stdout, a line to stderr, and exits 3 (readback).
func bornModes(mode string, args []string) (int, bool) {
	switch {
	case mode == "in-job" && len(args) > 0:
		return inJobs(args), true
	case mode == "readback" && len(args) > 0:
		return readback(), true
	}
	return heldModes(mode, args)
}

// inJobs is the in-job helper.
func inJobs(names []string) int {
	var b strings.Builder
	isIn := windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")
	for _, name := range names {
		job, err := openJob(jobQuery, name)
		if err != nil {
			return wrote(0, err)
		}
		var in int32
		r, _, callErr := isIn.Call(uintptr(windows.CurrentProcess()), uintptr(job), uintptr(unsafe.Pointer(&in))) //nolint:gosec // G103: the call writes its answer to in, by its address
		closed := windows.CloseHandle(job)
		if r == 0 {
			return wrote(0, callErr)
		}
		if closed != nil {
			return wrote(0, closed)
		}
		fmt.Fprintf(&b, "%s %s\n", name, yesNo(in != 0))
	}
	return wrote(os.Stdout.WriteString(b.String()))
}

// readback is the readback helper.
func readback() int {
	cwd, err := os.Getwd()
	if err != nil {
		return wrote(0, err)
	}
	in, err := io.ReadAll(os.Stdin)
	if err != nil {
		return wrote(0, err)
	}
	env := os.Environ()
	slices.Sort(env)
	console := "none"
	if pids := attached(); pids != "none" {
		console = "own"
		if strings.Contains(pids, " ") {
			console = "shared"
		}
	}
	if code := wrote(fmt.Fprintf(os.Stdout, "args %q\ncwd %s\nenv %q\nstdin %q\nconsole %s\nwindow %s\nstdout %sstderr %s",
		os.Args, cwd, env, in, console, window(), handleKind(windows.STD_OUTPUT_HANDLE), handleKind(windows.STD_ERROR_HANDLE))); code != 0 {
		return code
	}
	if code := wrote(os.Stderr.WriteString("to stderr\n")); code != 0 {
		return code
	}
	return 3
}
