//go:build linux || windows

package memory

import "errors"

// errNoPages is the Unread line on Linux and Windows of each page count macOS alone gives.
var errNoPages = errors.New("macOS alone gives it; this system's own figure of what it can reclaim is Available")

// unreadPages leaves the page counts unread, Free, Speculative, Inactive, Purgeable and External,
// each with errNoPages's line.
func (r *Reading) unreadPages() {
	for _, f := range [...]string{"Free", "Speculative", "Inactive", "Purgeable", "External"} {
		r.unread(f, errNoPages)
	}
}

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
