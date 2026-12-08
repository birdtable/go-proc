//go:build linux || windows

package memory

import "strconv"

// figure is the size p points to, or nil, for a row's message: a *uint64 printed by %v is its
// address.
func figure(p *uint64) string {
	if p == nil {
		return "nil"
	}
	return strconv.FormatUint(*p, 10)
}
