//go:build !darwin

package proc

// symbol is no private function: this system has none to look up.
func symbol(string) uintptr { return 0 }

// responsibleOther is 0: this system has no responsible process.
func responsibleOther(int) int { return 0 }

// responsibleFor gives none: this system has no responsible process.
func responsibleFor(int) (int, bool) { return 0, false }
