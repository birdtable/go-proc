//go:build unix

package proc

import (
	"slices"
	"strings"
)

// execEnv is env as os/exec gives it to a program it starts, for an exec that does not go through it,
// the shim's on macOS and Replace's: the last entry of each name, in the order of those entries, an
// entry with no "=" kept as it is and an empty one dropped. An entry holding a NUL is errNUL, as
// os/exec refuses one.
func execEnv(env []string) ([]string, error) {
	saw := make(map[string]bool, len(env))
	out := make([]string, 0, len(env))
	for _, kv := range slices.Backward(env) {
		if strings.IndexByte(kv, 0) >= 0 {
			return nil, errNUL
		}
		i := strings.Index(kv, "=")
		if i == 0 { // a name that starts with "=", as Windows writes some, is os/exec's too
			i = strings.Index(kv[1:], "=") + 1
		}
		switch {
		case i < 0 && kv != "":
			out = append(out, kv)
		case i >= 0 && !saw[kv[:i]]:
			saw[kv[:i]] = true
			out = append(out, kv)
		}
	}
	slices.Reverse(out)
	return out, nil
}
