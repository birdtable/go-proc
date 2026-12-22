//go:build linux

package sandbox

import (
	"path/filepath"

	"golang.org/x/sys/unix" //nolint:depguard // arch.ports.23: mayRunHere asks access(2) with X_OK, which syscall does not name
)

// runHere is Run on Linux: the block set on this process, with the files
// held to n, then the exec.
func runHere(n named, prog string, argv, environ []string) error {
	return runLinux(linuxKernel{}, builtArch, n, prog, argv, environ)
}

// checkHere is Check on Linux: the filter for this architecture, Landlock and,
// with folders, what RunHolding needs for them, asked of this kernel, with
// nothing set.
func checkHere(n named) error { return checkLinux(linuxKernel{}, builtArch, n) }

// runSignalsHere is RunSignals on Linux: Landlock's signal scope set on this process, then the exec.
func runSignalsHere(prog string, argv, environ []string) error {
	return runLinuxSignals(linuxKernel{}, prog, argv, environ)
}

// checkSignalsHere is CheckSignals on Linux: Landlock asked of this kernel, with nothing set.
func checkSignalsHere() error { return checkLinuxSignals(linuxKernel{}) }

// blockHere is the Block Check says Linux gives: its row of blockOn.
func blockHere() Block { return blockOn("linux") }

// programsHere is Programs on Linux: its row of programsOn.
func programsHere() []string { return programsOn("linux") }

// realHere is a folder's real path, and no more of the way to it.
func realHere(name string) (walked, error) {
	file, err := filepath.EvalSymlinks(name)
	return walked{file: file}, err //nolint:wrapcheck // realFolder wraps it, and names the folder
}

// programHere is how the Linux block holds the program: its path walked, with the 40 links of
// MAXSYMLINKS, and its real file beneath a folder, as Landlock holds it at the exec. A link on the
// path is not held, as Landlock has no right for a lookup.
func programHere() programRule { return programRule{walks: true, maxLinks: 40} }

// mayRunHere is nil when this caller may run the file, as access(2) with X_OK asks the kernel. The
// Linux rule holds no interpreter, so the walk never asks it: Landlock holds the exec itself.
func mayRunHere(file string) error { return unix.Access(file, unix.X_OK) }
