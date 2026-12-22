//go:build !linux && !darwin

package sandbox

import "path/filepath"

// runHere is Run on a system with no block: it refuses, and runs nothing.
func runHere(named, string, []string, []string) error { return runNone() }

// checkHere is Check on a system with no block: no.
func checkHere(named) error { return runNone() }

// runSignalsHere is RunSignals on a system with no block: it refuses, and runs nothing.
func runSignalsHere(string, []string, []string) error { return runNoSignals() }

// checkSignalsHere is CheckSignals on a system with no block: no.
func checkSignalsHere() error { return runNoSignals() }

// blockHere is the Block of a system with no block: nothing closed. Check
// never returns it with a yes, as checkHere refuses first.
func blockHere() Block { return Block{} }

// programsHere is Programs on a system with no block: none, as nothing runs.
func programsHere() []string { return nil }

// realHere is a folder's real path, and no more of the way to it.
func realHere(name string) (walked, error) {
	file, err := filepath.EvalSymlinks(name)
	return walked{file: file}, err //nolint:wrapcheck // realFolder wraps it, and names the folder
}

// loadHere is the folders a program needs to load on a system with no block: none, and the
// program is not read, as runHere and checkHere refuse.
func loadHere(string, string, []string) ([]string, error) { return nil, nil }

// programHere is how a system with no block holds the program: not at all, and its path is not
// walked, as runHere and checkHere refuse.
func programHere() programRule { return programRule{} }

// mayRunHere is whether a file may run on a system with no block: it is never asked, as no
// program rule holds an interpreter here, and it says so.
func mayRunHere(string) error { return runNone() }
