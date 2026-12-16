//go:build linux || windows

package memory

import "errors"

// errNoReclaimable is Reclaimable's Unread line on Linux and Windows.
var errNoReclaimable = errors.New("macOS alone gives it; this system's own figure of what it can reclaim is Available")

// inUseFromAvailable sets InUse to Total less Available, the memory in use as Linux and Windows
// count it, from the figures read already. An Available that is unread, or above the Total, leaves
// InUse unread too, with its own line.
func (r *Reading) inUseFromAvailable() {
	switch {
	case r.Available == nil:
		r.unread("InUse", errors.New("it is Total less Available, and Available is unread"))
	case *r.Available > r.Total:
		r.unread("InUse", errors.New("it is Total less Available, and Available is above Total"))
	default:
		v := r.Total - *r.Available
		r.InUse = &v
	}
}
