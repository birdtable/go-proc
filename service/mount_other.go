//go:build !darwin

package service

// mountKind is "" but on macOS, the one system Move asks it on.
func mountKind(string) (string, error) { return "", nil }
