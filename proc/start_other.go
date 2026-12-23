//go:build !windows

package proc

// bareNames are the names Bare gives a child here: PATH, LANG and HOME.
func bareNames() []string { return []string{"PATH", "LANG", "HOME"} }

// systemNames are the names a child here needs to start, or to find the system's own files, beyond
// PATH, LANG and the home names: none.
func systemNames() []string { return nil }

// envKey is an environment name as this system compares it: as written.
func envKey(name string) string { return name }

// oldWindows is nil: only a Windows can be too old to make a process in its job.
func oldWindows() error { return nil }

// programsOnly is whether Run starts only a program file, by its name: only on Windows.
const programsOnly = false

// startMayRun is whether a start that failed may have run its program: not here, where the start is
// one fork and exec, which gives its error before the program's first instruction.
const startMayRun = false
